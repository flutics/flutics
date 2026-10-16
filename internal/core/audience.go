package core

import (
	"context"
	"crypto/sha256"
	"strings"
	"time"

	"github.com/flutics/meadow/internal/auth"
	"github.com/flutics/meadow/internal/manifest"
	"github.com/jackc/pgx/v5"
)

const (
	AudienceInternal = "internal"
	AudienceExternal = "external"
	AudiencePublic   = "public"
)

// AppAudience is admin-controlled sharing for one app.
type AppAudience struct {
	Mode          string           `json:"mode"`
	PublicEnabled bool             `json:"public_enabled"`
	Members       []AudienceMember `json:"members,omitempty"`
}

type AudienceMember struct {
	Type string `json:"type"` // user | group
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ExternalUser is an external user in a workspace.
type ExternalUser struct {
	User      *User    `json:"user"`
	AppSlugs  []string `json:"apps,omitempty"`
	InvitedAt *time.Time `json:"invited_at,omitempty"`
}

func (s *Service) ensureAppAudience(ctx context.Context, appID string) error {
	_, err := s.DB.Exec(ctx, `insert into meadow.app_audience(app_id) values ($1) on conflict do nothing`, appID)
	return err
}

func (s *Service) GetAppAudience(ctx context.Context, appID string) (*AppAudience, error) {
	if err := s.ensureAppAudience(ctx, appID); err != nil {
		return nil, err
	}
	a := &AppAudience{Mode: AudienceInternal}
	err := s.DB.QueryRow(ctx, `select mode, public_enabled from meadow.app_audience where app_id = $1`, appID).Scan(&a.Mode, &a.PublicEnabled)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `select m.subject_type, m.subject_id,
		coalesce(u.name, g.name, '') from meadow.app_audience_members m
		left join meadow.users u on m.subject_type = 'user' and u.id = m.subject_id
		left join meadow.groups g on m.subject_type = 'group' and g.id = m.subject_id
		where m.app_id = $1 order by 3`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m AudienceMember
		rows.Scan(&m.Type, &m.ID, &m.Name)
		a.Members = append(a.Members, m)
	}
	return a, rows.Err()
}

type SetAppAudienceInput struct {
	Mode          string
	PublicEnabled bool
	Members       []AudienceMember
}

// SetAppAudience updates sharing; manifest access flags must allow external/public modes.
func (s *Service) SetAppAudience(ctx context.Context, wsID, appID, actorID string, m *manifest.Manifest, in SetAppAudienceInput) (*AppAudience, error) {
	mode := in.Mode
	if mode == "" {
		mode = AudienceInternal
	}
	if mode != AudienceInternal && mode != AudienceExternal && mode != AudiencePublic {
		return nil, errf(400, "mode must be internal, external or public")
	}
	if mode == AudiencePublic && !m.Access.Public {
		return nil, errf(400, "manifest access.public must be true before enabling public sharing")
	}
	if mode == AudienceExternal && !m.Access.External {
		return nil, errf(400, "manifest access.external must be true before sharing with external users")
	}
	if mode == AudiencePublic && !in.PublicEnabled {
		in.PublicEnabled = false
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := s.ensureAppAudienceTx(ctx, tx, appID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `update meadow.app_audience set mode = $2, public_enabled = $3, updated_at = now(), updated_by = $4 where app_id = $1`,
		appID, mode, in.PublicEnabled, nullable(actorID)); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from meadow.app_audience_members where app_id = $1`, appID); err != nil {
		return nil, err
	}
	for _, mem := range in.Members {
		if mem.Type != "user" && mem.Type != "group" {
			return nil, errf(400, "member type must be user or group")
		}
		if _, err := tx.Exec(ctx, `insert into meadow.app_audience_members(app_id, subject_type, subject_id) values ($1,$2,$3)`,
			appID, mem.Type, mem.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.Audit(ctx, wsID, actorID, "", "app.audience.update", appID, map[string]any{
		"mode": mode, "public_enabled": in.PublicEnabled, "members": len(in.Members),
	})
	return s.GetAppAudience(ctx, appID)
}

func (s *Service) ensureAppAudienceTx(ctx context.Context, tx pgx.Tx, appID string) error {
	_, err := tx.Exec(ctx, `insert into meadow.app_audience(app_id) values ($1) on conflict do nothing`, appID)
	return err
}

func (s *Service) IsExternalMember(ctx context.Context, wsID, userID string) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists(select 1 from meadow.workspace_external_members where workspace_id = $1 and user_id = $2)`, wsID, userID).Scan(&ok)
	return ok, err
}

func (s *Service) IsInternalMember(ctx context.Context, wsID, userID string) bool {
	return s.IsMember(ctx, wsID, userID)
}

func (s *Service) AddExternalMember(ctx context.Context, wsID, userID string) error {
	_, err := s.DB.Exec(ctx, `insert into meadow.workspace_external_members(workspace_id, user_id) values ($1,$2) on conflict do nothing`, wsID, userID)
	return err
}

// CreateExternalUser creates an external user and optional invite token hash (caller emails the link).
func (s *Service) CreateExternalUser(ctx context.Context, orgID, wsID, email, name, password, actorID string, appIDs []string) (*User, string, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	u, err := s.CreateUser(ctx, orgID, email, name, password, "invite", nil)
	if err != nil {
		return nil, "", err
	}
	if _, err := s.DB.Exec(ctx, `update meadow.users set kind = 'external' where id = $1`, u.ID); err != nil {
		return nil, "", err
	}
	u.Kind = "external"
	if err := s.AddExternalMember(ctx, wsID, u.ID); err != nil {
		return nil, "", err
	}
	raw := auth.NewToken("inv")
	hash := sha256.Sum256([]byte(raw))
	exp := time.Now().Add(7 * 24 * time.Hour)
	if _, err := s.DB.Exec(ctx, `insert into meadow.external_invites(workspace_id, email, user_id, token_hash, expires_at, invited_by, app_ids)
		values ($1,$2,$3,$4,$5,$6,$7)`, wsID, email, u.ID, hash[:], exp, nullable(actorID), appIDs); err != nil {
		return nil, "", err
	}
	for _, appID := range appIDs {
		if err := s.grantExternalUserApp(ctx, appID, u.ID); err != nil {
			return nil, "", err
		}
	}
	s.Audit(ctx, wsID, actorID, "", "external.invite", email, map[string]any{"user_id": u.ID, "apps": appIDs})
	return u, raw, nil
}

func (s *Service) grantExternalUserApp(ctx context.Context, appID, userID string) error {
	if err := s.ensureAppAudience(ctx, appID); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `update meadow.app_audience set mode = 'external', updated_at = now() where app_id = $1 and mode = 'internal'`, appID)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into meadow.app_audience_members(app_id, subject_type, subject_id) values ($1,'user',$2) on conflict do nothing`, appID, userID)
	return err
}

// AcceptExternalInvite validates a magic link and optionally sets a password.
func (s *Service) AcceptExternalInvite(ctx context.Context, rawToken, password string) (*User, error) {
	hash := sha256.Sum256([]byte(strings.TrimSpace(rawToken)))
	var userID, wsID string
	var accepted *time.Time
	err := s.DB.QueryRow(ctx, `select user_id, workspace_id, accepted_at from meadow.external_invites
		where token_hash = $1 and expires_at > now()`, hash[:]).Scan(&userID, &wsID, &accepted)
	if noRows(err) {
		return nil, errf(400, "invite is invalid or expired")
	}
	if err != nil {
		return nil, err
	}
	if accepted != nil {
		return s.GetUser(ctx, userID)
	}
	if password != "" {
		if err := s.SetPassword(ctx, userID, password); err != nil {
			return nil, err
		}
	}
	s.DB.Exec(ctx, `update meadow.external_invites set accepted_at = now() where token_hash = $1`, hash[:])
	return s.GetUser(ctx, userID)
}

func (s *Service) ListExternalUsers(ctx context.Context, wsID string) ([]*ExternalUser, error) {
	rows, err := s.DB.Query(ctx, `select u.id from meadow.users u
		join meadow.workspace_external_members m on m.user_id = u.id
		where m.workspace_id = $1 and u.kind = 'external' order by u.email`, wsID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	out := []*ExternalUser{}
	for _, id := range ids {
		u, err := s.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		u.Kind = "external"
		eu := &ExternalUser{User: u}
		slugs, _ := s.externalUserAppSlugs(ctx, wsID, id)
		eu.AppSlugs = slugs
		out = append(out, eu)
	}
	return out, nil
}

func (s *Service) externalUserAppSlugs(ctx context.Context, wsID, userID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select distinct a.slug from meadow.apps a
		join meadow.app_audience_members m on m.app_id = a.id
		where a.workspace_id = $1 and m.subject_type = 'user' and m.subject_id = $2`, wsID, userID)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		slugs = append(slugs, s)
	}
	return slugs, rows.Err()
}

// ListExternalApps returns apps an external user may open in a workspace.
func (s *Service) ListExternalApps(ctx context.Context, wsID, userID string) ([]*AppInfo, error) {
	rows, err := s.DB.Query(ctx, appSelect+` where a.workspace_id = $1 and a.id in (
		select distinct am.app_id from meadow.app_audience_members am where am.subject_type = 'user' and am.subject_id = $2
		union
		select distinct am.app_id from meadow.app_audience_members am
			join meadow.group_members gm on am.subject_type = 'group' and gm.group_id = am.subject_id
		where gm.user_id = $2
		union
		select aud.app_id from meadow.app_audience aud where aud.mode = 'public' and aud.public_enabled
	) order by a.name`, wsID, userID)
	if err != nil {
		return nil, err
	}
	return s.scanApps(ctx, rows)
}

// RuntimeAccess describes who is calling app runtime.
type RuntimeAccess struct {
	Anonymous bool
	External  bool
	Internal  bool
}

// CheckRuntimeAccess returns nil when the caller may run the given query or action.
// CheckPublicAppAccess verifies anonymous visitors may open the app shell.
func (s *Service) CheckPublicAppAccess(_ context.Context, m *manifest.Manifest, aud *AppAudience) error {
	if aud.Mode != AudiencePublic || !aud.PublicEnabled || !m.Access.Public {
		return errf(403, "this app is not public")
	}
	return nil
}

func (s *Service) CheckRuntimeAccess(ctx context.Context, appID, userID string, m *manifest.Manifest, aud *AppAudience, id *Identity, queryID, actionID string) error {
	if queryID == "" && actionID == "" {
		return nil
	}
	anon := id.Kind == "anonymous"
	ext := id.Kind == "external"
	isAction := actionID != ""
	opID := actionID
	var allowExt, allowAnon bool
	if isAction {
		a := m.Action(actionID)
		if a == nil {
			return errf(404, "action %q not found", actionID)
		}
		allowExt, allowAnon = a.AllowExternal, a.AllowAnonymous
		opID = actionID
	} else {
		q := m.Query(queryID)
		if q == nil {
			return errf(404, "query %q not found", queryID)
		}
		allowExt, allowAnon = q.AllowExternal, q.AllowAnonymous
		opID = queryID
	}
	if anon {
		if aud.Mode != AudiencePublic || !aud.PublicEnabled || !m.Access.Public {
			return errf(403, "this app is not public")
		}
		if isAction && !allowAnon {
			return errf(403, "action %q does not allow anonymous access", opID)
		}
		if !isAction && !allowAnon {
			return errf(403, "query %q does not allow anonymous access", opID)
		}
		return nil
	}
	if ext {
		if !m.Access.External {
			return errf(403, "this app does not allow external users")
		}
		if aud.Mode == AudienceInternal {
			return errf(403, "this app is internal only")
		}
		if !allowExt && !isAction {
			return errf(403, "query %q does not allow external users", opID)
		}
		if !allowExt && isAction {
			return errf(403, "action %q does not allow external users", opID)
		}
		if !s.userInAudience(ctx, appID, userID) && aud.Mode != AudiencePublic {
			return errf(403, "you do not have access to this app")
		}
		if aud.Mode == AudiencePublic && !aud.PublicEnabled {
			// external user on public app still needs audience membership unless public mode
		}
		return nil
	}
	// internal workspace member
	if aud.Mode == AudienceInternal || aud.Mode == AudienceExternal {
		return nil
	}
	// public mode: internal members keep full access
	return nil
}

// CanUseAppShell checks an external user may open an app iframe.
func (s *Service) CanUseAppShell(ctx context.Context, appID, userID string) error {
	aud, err := s.GetAppAudience(ctx, appID)
	if err != nil {
		return err
	}
	if aud.Mode == AudienceInternal {
		return errf(403, "this app is internal only")
	}
	if !s.userInAudience(ctx, appID, userID) {
		return errf(403, "you do not have access to this app")
	}
	return nil
}

func (s *Service) userInAudience(ctx context.Context, appID, userID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(
		select 1 from meadow.app_audience_members where app_id = $1 and subject_type = 'user' and subject_id = $2
		union all
		select 1 from meadow.app_audience_members am join meadow.group_members gm on gm.group_id = am.subject_id
		where am.app_id = $1 and am.subject_type = 'group' and gm.user_id = $2)`, appID, userID).Scan(&ok)
	return ok
}

func (s *Service) LoadIdentityForUser(ctx context.Context, u *User, wsID string) (*Identity, error) {
	id := &Identity{UserID: u.ID, Email: u.Email, Name: u.Name, Kind: u.Kind, Groups: []string{}}
	if u.Kind == "" {
		id.Kind = "internal"
	}
	if u.Kind == "anonymous" {
		id.UserID = ""
		return id, nil
	}
	rows, err := s.DB.Query(ctx, `select g.name, g.slug from meadow.group_members gm join meadow.groups g on g.id = gm.group_id where gm.user_id = $1 and g.workspace_id = $2`, u.ID, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n, sl string
		rows.Scan(&n, &sl)
		id.Groups = append(id.Groups, strings.ToLower(n), sl)
	}
	return id, nil
}

func AnonymousIdentity() *Identity {
	return &Identity{Kind: "anonymous", Groups: []string{}}
}

func (s *Service) audienceForApp(ctx context.Context, appID string) (*AppAudience, error) {
	return s.GetAppAudience(ctx, appID)
}

func runtimeRateKey(ctx context.Context, id *Identity, appID, opID string) string {
	actor := id.UserID
	if id.Kind == "anonymous" || actor == "" {
		actor = "anon:" + RequestMetaFrom(ctx).IP
	}
	return appID + ":" + opID + ":" + actor
}
