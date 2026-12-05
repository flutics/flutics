// Package deploys publishes apps from linked GitHub repositories. Events arrive
// through the control plane's connections broker; the cell never holds a GitHub
// credential.
package deploys

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/cpintegrations"
	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Provider is the broker provider these links deploy from.
const Provider = "github"

// Broker calls the control plane (cpintegrations.Client).
type Broker interface {
	Do(ctx context.Context, who cpintegrations.Caller, perm, method, provider, route string, in, out any) error
}

// Service owns repository links and the deploy worker.
type Service struct {
	Core   *core.Service
	Broker Broker       // nil: not configured
	HTTP   *http.Client // archive downloads; nil uses a client that follows no redirect
	// OnPublish runs after a deploy publishes, to drop this instance's caches.
	OnPublish func()
}

// Link connects one branch of a repository to one app of a workspace.
type Link struct {
	ID        string    `json:"id"`
	AccountID string    `json:"account_id"`
	Repo      string    `json:"repo"`
	Branch    string    `json:"branch"`
	Directory string    `json:"directory"`
	AppSlug   string    `json:"app_slug"`
	CreatedAt time.Time `json:"created_at"`
	// The latest deploy, empty before the first push.
	Status string `json:"status,omitempty"`
	SHA    string `json:"sha,omitempty"`
	Error  string `json:"error,omitempty"`
}

var (
	accountRe = regexp.MustCompile(`^[0-9]{1,20}$`)
	repoRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	slugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

func (l *Link) validate() error {
	l.Repo, l.Branch, l.AppSlug = strings.TrimSpace(l.Repo), strings.TrimSpace(l.Branch), strings.TrimSpace(l.AppSlug)
	l.Directory = strings.Trim(strings.TrimSpace(l.Directory), "/")
	bad := func(msg string) error { return &core.Error{Status: 422, Msg: msg} }
	switch {
	case !accountRe.MatchString(l.AccountID):
		return bad("choose a connected GitHub account")
	case !repoRe.MatchString(l.Repo) || l.Repo == "." || l.Repo == "..":
		return bad("repository must be a name without the owner")
	case l.Branch == "" || len(l.Branch) > 255 || strings.Contains(l.Branch, "..") || strings.ContainsAny(l.Branch, " ~^:?*[\\\x00\n\t"):
		return bad("invalid branch name")
	case l.Directory != "" && (len(l.Directory) > 200 || path.Clean(l.Directory) != l.Directory || strings.Contains(l.Directory, "..") || strings.Contains(l.Directory, "\\") || l.Directory == "."):
		return bad("directory must be a relative path inside the repository")
	case !slugRe.MatchString(l.AppSlug):
		return bad("app slug is required")
	}
	return nil
}

// OrgAdmin reports whether the user is an active administrator of the org. A
// connected GitHub account can reach every repository of the installation, so
// being an administrator of one workspace is not enough to link them.
func (s *Service) OrgAdmin(ctx context.Context, orgID org.ID, userID string) (bool, error) {
	var ok bool
	err := s.Core.DB.QueryRow(ctx, `select exists(select 1 from flutics.users u
		left join flutics.org_members m on m.user_id = u.id and m.org_id = $1
		where u.id = $2 and u.status = 'active' and (u.is_instance_admin or m.role = 'admin'))`, orgID.String(), userID).Scan(&ok)
	return ok, err
}

// Caller describes the org and user of a broker request.
func (s *Service) Caller(ctx context.Context, orgID org.ID, userID string) (cpintegrations.Caller, error) {
	who := cpintegrations.Caller{OrgID: orgID.String(), UserID: userID}
	if err := s.Core.DB.QueryRow(ctx, `select slug from flutics.orgs where id = $1`, orgID.String()).Scan(&who.OrgSlug); err != nil {
		return who, err
	}
	if err := s.Core.DB.QueryRow(ctx, `select email from flutics.users where id = $1`, userID).Scan(&who.Email); err != nil {
		return who, err
	}
	who.Issuer = "https://" + who.OrgSlug + "." + s.Core.Cfg.Cell.BaseDomain
	return who, nil
}

// Create stores a link. The caller has checked workspaces:update and OrgAdmin.
func (s *Service) Create(ctx context.Context, orgID org.ID, wsID, userID string, l Link) (Link, error) {
	if err := l.validate(); err != nil {
		return l, err
	}
	err := s.Core.DB.QueryRow(ctx, `insert into flutics.repo_links(org_id, workspace_id, account_id, repo, branch, directory, app_slug, created_by)
		values ($1,$2,$3,$4,$5,$6,$7,$8) returning id::text, created_at`,
		orgID.String(), wsID, l.AccountID, l.Repo, l.Branch, l.Directory, l.AppSlug, userID).Scan(&l.ID, &l.CreatedAt)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return l, &core.Error{Status: 409, Msg: "this app already has a repository link"}
	}
	return l, err
}

// List returns the links of a workspace with their latest deploy.
func (s *Service) List(ctx context.Context, wsID string) ([]Link, error) {
	rows, err := s.Core.DB.Query(ctx, `select l.id::text, l.account_id, l.repo, l.branch, l.directory, l.app_slug, l.created_at,
			coalesce(d.status,''), coalesce(d.sha,''), coalesce(d.error,'')
		from flutics.repo_links l
		left join lateral (select status, sha, error from flutics.deploys where link_id = l.id order by created_at desc limit 1) d on true
		where l.workspace_id = $1 order by l.created_at`, wsID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Link, error) {
		var l Link
		err := r.Scan(&l.ID, &l.AccountID, &l.Repo, &l.Branch, &l.Directory, &l.AppSlug, &l.CreatedAt, &l.Status, &l.SHA, &l.Error)
		return l, err
	})
	if out == nil {
		out = []Link{}
	}
	return out, err
}

// Delete removes a link of the workspace and its deploy rows.
func (s *Service) Delete(ctx context.Context, wsID, id string) error {
	tag, err := s.Core.DB.Exec(ctx, `delete from flutics.repo_links where workspace_id = $1 and id::text = $2`, wsID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.ErrNotFound
	}
	return nil
}

type pushEvent struct {
	Type       string `json:"type"`
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		Name string `json:"name"`
	} `json:"repository"`
}

// Handle queues one deploy per matching link of the delivery's org. An event
// that matches nothing is accepted, so the control plane does not retry it.
func (s *Service) Handle(ctx context.Context, orgID org.ID, d cell.IntegrationDelivery) error {
	var e pushEvent
	if err := json.Unmarshal(d.Event, &e); err != nil {
		return err
	}
	branch, ok := strings.CutPrefix(e.Ref, "refs/heads/")
	if e.Type != "push" || e.Deleted || !ok {
		return nil
	}
	// The delivery id repeats when the control plane retries.
	tag, err := s.Core.DB.Exec(ctx, `insert into flutics.deploys(org_id, workspace_id, trigger, status, repo, ref, sha, delivery_id, link_id)
		select l.org_id, l.workspace_id, 'github', 'queued', l.repo, $4, $5, 'github:' || $6::text || ':' || l.id::text, l.id
		from flutics.repo_links l
		where l.org_id = $1 and l.account_id = $2 and lower(l.repo) = lower($3) and l.branch = $7
		on conflict do nothing`,
		orgID.String(), d.AccountID, e.Repository.Name, e.Ref, e.After, d.DeliveryID, branch)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "github push", "queued", tag.RowsAffected())
	return nil
}
