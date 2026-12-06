package deploys

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpintegrations"
	flm "github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

const (
	poll        = 5 * time.Second
	lease       = 10 * time.Minute // longer than deployLimit
	deployLimit = 5 * time.Minute
	maxAttempts = 5
)

// Run deploys queued pushes until ctx ends. Any number of instances may run it.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("deploy worker", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// RunOnce runs at most one deploy for every active org.
//
// shortcut: orgs are served one after another, so a slow deploy delays the rest;
// run orgs concurrently when a cell sees enough pushes to queue.
func (s *Service) RunOnce(ctx context.Context) error {
	rows, err := s.Core.DB.Query(org.WithSystem(ctx), `select slug from flutics.orgs where status = 'active'`)
	if err != nil {
		return err
	}
	slugs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var errs []error
	for _, slug := range slugs {
		o, err := s.Core.LookupOrgBySlug(org.WithSystem(ctx), org.Slug(slug))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, s.next(core.WithRequestOrg(ctx, &core.RequestOrg{Org: *o}), o.ID))
	}
	return errors.Join(errs...)
}

type job struct {
	linkID, wsID, createdBy string
	link                    Link
	deploys                 []string
	attempts                int
}

// claim takes one link with due work. Every queued push of the link is settled
// by one deploy of the branch head.
func (s *Service) claim(ctx context.Context, orgID org.ID) (*job, error) {
	j := &job{}
	err := s.Core.DB.QueryRow(ctx, `update flutics.repo_links set busy_until = now() + make_interval(secs => $2)
		where id = (select l.id from flutics.repo_links l
			join flutics.workspaces w on w.id = l.workspace_id
			where l.org_id = $1 and (l.busy_until is null or l.busy_until < now())
			and exists (select 1 from flutics.deploys d where d.link_id = l.id and d.status = 'queued' and d.next_attempt_at <= now())
			order by l.id for update of l skip locked limit 1)
		returning id::text, workspace_id::text, created_by::text, account_id, repo, branch, directory, app_slug`,
		orgID.String(), lease.Seconds()).Scan(&j.linkID, &j.wsID, &j.createdBy, &j.link.AccountID, &j.link.Repo, &j.link.Branch, &j.link.Directory, &j.link.AppSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.Core.DB.Query(ctx, `update flutics.deploys set attempts = attempts + 1 where link_id = $1 and status = 'queued' returning id::text, attempts`, j.linkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		// A newer push gets its full number of attempts.
		if j.attempts == 0 || n < j.attempts {
			j.attempts = n
		}
		j.deploys = append(j.deploys, id)
	}
	return j, rows.Err()
}

func (s *Service) next(ctx context.Context, orgID org.ID) error {
	j, err := s.claim(ctx, orgID)
	if err != nil || j == nil {
		return err
	}
	var out outcome
	if j.attempts > maxAttempts {
		// Reached only when earlier attempts ended without recording a result.
		err = permanent("gave up after %d attempts", maxAttempts)
	} else {
		dctx, cancel := context.WithTimeout(ctx, deployLimit)
		out, err = s.deploy(dctx, orgID, j)
		cancel()
	}
	return s.finish(context.WithoutCancel(ctx), j, out, err)
}

type outcome struct {
	sha string
	who cpintegrations.Caller
}

func (s *Service) finish(ctx context.Context, j *job, out outcome, deployErr error) error {
	status, msg, wait := "success", "", time.Duration(0)
	if deployErr != nil {
		msg = deployErr.Error()
		if len(msg) > 2000 {
			msg = msg[:2000]
			for !utf8.ValidString(msg) {
				msg = msg[:len(msg)-1]
			}
		}
		var p *permanentError
		if errors.As(deployErr, &p) || j.attempts >= maxAttempts {
			status = "failed"
		} else {
			status, wait = "queued", 30*time.Second<<min(j.attempts, 6)
		}
		slog.WarnContext(ctx, "deploy", "link", j.linkID, "status", status, "err", msg)
	}
	// app_id stays null: a redelivery is deduplicated on (delivery_id, app_id).
	_, err := s.Core.DB.Exec(ctx, `update flutics.deploys set status = $2, error = nullif($3,''), sha = coalesce(nullif($4,''), sha),
		next_attempt_at = now() + make_interval(secs => $5) where id::text = any($1)`,
		j.deploys, status, msg, out.sha, wait.Seconds())
	_, rerr := s.Core.DB.Exec(ctx, `update flutics.repo_links set busy_until = null where id = $1`, j.linkID)
	if err == nil && rerr == nil && out.sha != "" && status != "queued" {
		desc, state := "Published to Flutics", "success"
		if status == "failed" {
			desc, state = "Deploy failed. See Flutics for details.", "failure"
		}
		s.report(ctx, out.who, j, out.sha, state, desc)
	}
	return errors.Join(err, rerr)
}

// report sets the commit status. It is informational: a failure is only logged.
func (s *Service) report(ctx context.Context, who cpintegrations.Caller, j *job, sha, state, desc string) {
	in := map[string]string{"account_id": j.link.AccountID, "repo": j.link.Repo, "sha": sha, "state": state, "description": desc}
	if err := s.Broker.Do(ctx, who, cpintegrations.PermStatus, "POST", Provider, "status", in, nil); err != nil {
		slog.WarnContext(ctx, "deploy commit status", "link", j.linkID, "err", err)
	}
}

// publishPerms rechecks that the link's creator may still do what the link does,
// and returns only the permissions a push may use.
func (s *Service) publishPerms(ctx context.Context, orgID org.ID, j *job) (rbac.Set, error) {
	admin, err := s.OrgAdmin(ctx, orgID, j.createdBy)
	if err != nil {
		return nil, err
	}
	perms, err := rbac.Effective(ctx, s.Core.DB, j.createdBy, j.wsID)
	if err != nil {
		return nil, err
	}
	allowed := perms.Intersect([]string{rbac.AppsCreate, rbac.AppsUpdate})
	if !admin || !perms.Has(rbac.WorkspacesUpdate) || len(allowed) == 0 {
		return nil, permanent("the user who created this link may no longer deploy it; delete the link and create it again")
	}
	return allowed, nil
}

func (s *Service) deploy(ctx context.Context, orgID org.ID, j *job) (outcome, error) {
	var out outcome
	if s.Broker == nil {
		return out, errors.New("control plane integrations are not configured")
	}
	perms, err := s.publishPerms(ctx, orgID, j)
	if err != nil {
		return out, err
	}
	if out.who, err = s.Caller(ctx, orgID, j.createdBy); err != nil {
		return out, err
	}
	var src struct {
		SHA string `json:"sha"`
		URL string `json:"url"`
	}
	ref := "refs/heads/" + j.link.Branch
	err = s.Broker.Do(ctx, out.who, cpintegrations.PermSource, "POST", Provider, "source",
		map[string]string{"account_id": j.link.AccountID, "repo": j.link.Repo, "ref": ref}, &src)
	var refused *cpintegrations.Error
	if errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500 && refused.Status != 429 {
		return out, permanent("GitHub source is not available (%s): check the connection, repository and branch", refused.Code)
	}
	if err != nil {
		return out, err
	}
	out.sha = src.SHA
	s.report(ctx, out.who, j, src.SHA, "pending", "Deploying to Flutics")
	man, files, err := s.download(ctx, src.URL, j.link.Directory)
	if err != nil {
		return out, err
	}
	m, err := flm.Parse(man)
	if err != nil {
		return out, permanent("%s: %v", manifest, err)
	}
	// Whoever can push must not choose which app is replaced.
	if m.Slug != j.link.AppSlug {
		return out, permanent("%s names app %q, but this link deploys %q", manifest, m.Slug, j.link.AppSlug)
	}
	if err := refuseRawSQL(m); err != nil {
		return out, err
	}
	bundle, err := bundler.BuildFiles(files, true)
	if err != nil {
		return out, permanent("build: %v", err)
	}
	_, err = s.Core.Publish(ctx, core.PublishInput{
		WorkspaceID: j.wsID, ManifestYAML: man, Bundle: bundle, Force: false,
		ActorID: j.createdBy, Perms: perms, Trigger: "git", GitSHA: src.SHA, GitRef: ref,
	})
	if e, ok := core.AsError(err); ok && e.Status < 500 {
		return out, permanent("publish: %s", e.Msg)
	}
	if err != nil {
		return out, fmt.Errorf("publish: %w", err)
	}
	if s.OnPublish != nil {
		s.OnPublish()
	}
	return out, nil
}

// refuseRawSQL stops the manifest fields that run free-form SQL at publish with
// the publisher's rights (table migrate, post_migrate and hooks). A push may
// carry them only through the CLI, where a person publishes them. Query, action
// and policy SQL stays: it runs later under the app's own restricted role.
func refuseRawSQL(m *flm.Manifest) error {
	for _, t := range m.Tables {
		for field, stmts := range map[string][]string{"migrate": t.Migrate, "post_migrate": t.PostMigrate, "hooks": t.Hooks} {
			if len(stmts) > 0 {
				return permanent("tables.%s.%s: raw SQL is not allowed in a repository deploy; publish it with the CLI", t.Name, field)
			}
		}
	}
	return nil
}
