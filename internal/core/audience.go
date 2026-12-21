package core

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/google/uuid"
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
	User      *User      `json:"user"`
	AppSlugs  []string   `json:"apps,omitempty"`
	InvitedAt *time.Time `json:"invited_at,omitempty"`
}

// PendingExternalInvite is an outstanding external invite (no secrets).
type PendingExternalInvite struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Apps      []string  `json:"apps,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Service) ensureAppAudience(ctx context.Context, appID string) error {
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.app_audience(app_id, org_id) values ($1,$2) on conflict do nothing`, appID, oid)
	return err
}

func (s *Service) GetAppAudience(ctx context.Context, appID string) (*AppAudience, error) {
	if err := s.ensureAppAudience(ctx, appID); err != nil {
		return nil, err
	}
	a := &AppAudience{Mode: AudienceInternal}
	err := s.DB.QueryRow(ctx, `select mode, public_enabled from flutics.app_audience where app_id = $1`, appID).Scan(&a.Mode, &a.PublicEnabled)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `select m.subject_type, m.subject_id,
		coalesce(u.name, g.name, '') from flutics.app_audience_members m
		left join flutics.users u on m.subject_type = 'user' and u.id = m.subject_id
		left join flutics.groups g on m.subject_type = 'group' and g.id = m.subject_id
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
	Mode          string           `json:"mode"`
	PublicEnabled bool             `json:"public_enabled"`
	Members       []AudienceMember `json:"members"`
}

func (in *SetAppAudienceInput) UnmarshalJSON(b []byte) error {
	var raw struct {
		Mode                string           `json:"mode"`
		PublicEnabled       bool             `json:"public_enabled"`
		PublicEnabledLegacy bool             `json:"PublicEnabled"`
		Members             []AudienceMember `json:"members"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	in.Mode = raw.Mode
	in.PublicEnabled = raw.PublicEnabled || raw.PublicEnabledLegacy
	in.Members = raw.Members
	return nil
}

func (s *Service) validateAudienceMember(ctx context.Context, q pgx.Tx, wsID string, mem AudienceMember) error {
	if mem.Type != "user" && mem.Type != "group" {
		return errf(400, "member type must be user or group")
	}
	if mem.Type == "group" {
		var ok bool
		err := q.QueryRow(ctx, `select exists(select 1 from flutics.groups where id = $1 and workspace_id = $2)`, mem.ID, wsID).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return errf(400, "group %s is not in this workspace", mem.ID)
		}
		return nil
	}
	var ok bool
	err := q.QueryRow(ctx, `select exists(
		select 1 from flutics.workspace_members where workspace_id = $1 and user_id = $2
		union all
		select 1 from flutics.workspace_external_members where workspace_id = $1 and user_id = $2)`, wsID, mem.ID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errf(400, "user %s is not a member of this workspace", mem.ID)
	}
	return nil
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
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := s.ensureAppAudienceTx(ctx, tx, appID, oid); err != nil {
		return nil, err
	}
	for _, mem := range in.Members {
		if err := s.validateAudienceMember(ctx, tx, wsID, mem); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `update flutics.app_audience set mode = $2, public_enabled = $3, updated_at = now(), updated_by = $4 where app_id = $1`,
		appID, mode, in.PublicEnabled, nullable(actorID)); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.app_audience_members where app_id = $1`, appID); err != nil {
		return nil, err
	}
	for _, mem := range in.Members {
		if _, err := tx.Exec(ctx, `insert into flutics.app_audience_members(app_id, org_id, subject_type, subject_id) values ($1,$2,$3,$4)`,
			appID, oid, mem.Type, mem.ID); err != nil {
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

func (s *Service) ensureAppAudienceTx(ctx context.Context, tx pgx.Tx, appID string, oid uuid.UUID) error {
	_, err := tx.Exec(ctx, `insert into flutics.app_audience(app_id, org_id) values ($1,$2) on conflict do nothing`, appID, oid)
	return err
}

func (s *Service) IsExternalMember(ctx context.Context, wsID, userID string) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.workspace_external_members where workspace_id = $1 and user_id = $2)`, wsID, userID).Scan(&ok)
	return ok, err
}

func (s *Service) AddExternalMember(ctx context.Context, wsID, userID string) error {
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.workspace_external_members(workspace_id, user_id, org_id) values ($1,$2,$3) on conflict do nothing`, wsID, userID, oid)
	return err
}

func (s *Service) appManifest(ctx context.Context, appID string) (*manifest.Manifest, error) {
	var mj []byte
	err := s.DB.QueryRow(ctx, `select v.manifest from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, appID).Scan(&mj)
	if err != nil {
		return nil, err
	}
	return manifest.FromJSON(mj)
}

// CreateExternalUser creates an external user, invite, and app grants in one transaction.
func (s *Service) CreateExternalUser(ctx context.Context, orgID, wsID, email, name, password, actorID string, appIDs []string) (*User, string, error) {
	if appIDs == nil {
		appIDs = []string{}
	}
	email = strings.TrimSpace(strings.ToLower(email))
	if !strings.Contains(email, "@") || len(email) > 254 {
		return nil, "", errf(400, "a valid email is required")
	}
	var hash *string
	if password != "" {
		h, err := auth.HashPassword(password)
		if err != nil {
			return nil, "", errf(400, "%v", err)
		}
		hash = &h
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback(ctx)
	u := &User{}
	err = tx.QueryRow(ctx, `insert into flutics.users(org_id, email, name, password_hash, source, kind)
		values ($1,$2,$3,$4,'invite','external') returning `+userCols, orgID, email, name, hash).Scan(
		&u.ID, &u.OrgID, &u.Email, &u.Name, &u.Kind, &u.Status, &u.Source, &u.ExternalID, &u.CreatedAt, &u.LastActiveAt, &u.PasswordHash)
	if isUnique(err) {
		return nil, "", errf(409, "a user with this email already exists")
	}
	if err != nil {
		return nil, "", err
	}
	if _, err := tx.Exec(ctx, `insert into flutics.workspace_external_members(workspace_id, user_id, org_id) values ($1,$2,$3)`, wsID, u.ID, orgID); err != nil {
		return nil, "", err
	}
	raw := auth.NewToken("inv")
	sum := sha256.Sum256([]byte(raw))
	exp := time.Now().Add(7 * 24 * time.Hour)
	if _, err := tx.Exec(ctx, `insert into flutics.external_invites(workspace_id, org_id, email, user_id, token_hash, expires_at, invited_by, app_ids)
		values ($1,$2,$3,$4,$5,$6,$7,$8)`, wsID, orgID, email, u.ID, sum[:], exp, nullable(actorID), appIDs); err != nil {
		return nil, "", err
	}
	for _, appID := range appIDs {
		if err := s.grantExternalUserAppTx(ctx, tx, appID, u.ID); err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", err
	}
	s.Audit(ctx, wsID, actorID, "", "external.invite", email, map[string]any{"user_id": u.ID, "apps": appIDs})
	return u, raw, nil
}

func (s *Service) grantExternalUserAppTx(ctx context.Context, tx pgx.Tx, appID, userID string) error {
	m, err := s.appManifestTx(ctx, tx, appID)
	if err != nil {
		return err
	}
	if !m.Access.External {
		return errf(400, "app does not allow external sharing (access.external is false)")
	}
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return err
	}
	if err := s.ensureAppAudienceTx(ctx, tx, appID, oid); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.app_audience set mode = 'external', updated_at = now() where app_id = $1 and mode = 'internal'`, appID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into flutics.app_audience_members(app_id, org_id, subject_type, subject_id) values ($1,$2,'user',$3) on conflict do nothing`, appID, oid, userID)
	return err
}

func (s *Service) appManifestTx(ctx context.Context, tx pgx.Tx, appID string) (*manifest.Manifest, error) {
	var mj []byte
	err := tx.QueryRow(ctx, `select v.manifest from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id where a.id = $1`, appID).Scan(&mj)
	if err != nil {
		return nil, err
	}
	return manifest.FromJSON(mj)
}

// AcceptExternalInvite validates a magic link (single-use) and optionally sets a password.
func (s *Service) AcceptExternalInvite(ctx context.Context, rawToken, password string) (*User, error) {
	hash := sha256.Sum256([]byte(strings.TrimSpace(rawToken)))
	var userID string
	err := s.DB.QueryRow(ctx, `update flutics.external_invites ei set accepted_at = now()
		from flutics.users u
		where ei.user_id = u.id and ei.token_hash = $1 and ei.accepted_at is null and ei.expires_at > now() and u.last_active_at is null
		returning ei.user_id`, hash[:]).Scan(&userID)
	if noRows(err) {
		return nil, errf(400, "invite is invalid, expired or already used")
	}
	if err != nil {
		return nil, err
	}
	if password != "" {
		if err := s.SetPassword(ctx, userID, password); err != nil {
			return nil, err
		}
	}
	return s.GetUser(ctx, userID)
}

func (s *Service) ListPendingExternalInvites(ctx context.Context, wsID string) ([]*PendingExternalInvite, error) {
	rows, err := s.DB.Query(ctx, `select ei.id, ei.email, ei.user_id, ei.created_at, ei.expires_at
		from flutics.external_invites ei
		join flutics.users u on u.id = ei.user_id
		where ei.workspace_id = $1 and ei.accepted_at is null and u.last_active_at is null
		order by ei.created_at desc`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*PendingExternalInvite
	for rows.Next() {
		inv := &PendingExternalInvite{}
		var userID string
		if err := rows.Scan(&inv.ID, &inv.Email, &userID, &inv.CreatedAt, &inv.ExpiresAt); err != nil {
			return nil, err
		}
		slugs, err := s.externalUserAppSlugs(ctx, wsID, userID)
		if err != nil {
			return nil, err
		}
		inv.Apps = slugs
		out = append(out, inv)
	}
	return out, rows.Err()
}

// RevokeExternalInvite deletes a pending invite and drops the invited user when safe.
func (s *Service) RevokeExternalInvite(ctx context.Context, wsID, inviteID, actorID string) error {
	if _, err := uuid.Parse(inviteID); err != nil {
		return errf(400, "invalid invite id")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var userID, email string
	err = tx.QueryRow(ctx, `with inv as (
			select ei.id, ei.user_id, ei.email
			from flutics.external_invites ei
			join flutics.users u on u.id = ei.user_id
			where ei.id = $1 and ei.workspace_id = $2 and ei.accepted_at is null and u.last_active_at is null
			for update of ei, u
		)
		delete from flutics.external_invites ei using inv
		where ei.id = inv.id
		returning inv.user_id, inv.email`, inviteID, wsID).Scan(&userID, &email)
	if noRows(err) {
		return errf(404, "invite not found")
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.workspace_external_members where workspace_id = $1 and user_id = $2`, wsID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.app_audience_members m using flutics.apps a
		where m.app_id = a.id and a.workspace_id = $1 and m.subject_type = 'user' and m.subject_id = $2`, wsID, userID); err != nil {
		return err
	}
	userRemoved := false
	var kind, source string
	var lastActive *time.Time
	if err := tx.QueryRow(ctx, `select kind, source, last_active_at from flutics.users where id = $1 for update`, userID).
		Scan(&kind, &source, &lastActive); err != nil {
		return err
	}
	if kind == "external" && source == "invite" && lastActive == nil {
		var blocked bool
		if err := tx.QueryRow(ctx, `select exists(
				select 1 from flutics.workspace_members where user_id = $1
				union all
				select 1 from flutics.workspace_external_members where user_id = $1
			)`, userID).Scan(&blocked); err != nil {
			return err
		}
		if !blocked {
			tx.Exec(ctx, `delete from flutics.group_members where user_id = $1`, userID)
			tx.Exec(ctx, `delete from flutics.role_bindings where subject_type = 'user' and subject_id = $1`, userID)
			tx.Exec(ctx, `delete from flutics.shares where subject_type = 'user' and subject_id = $1`, userID)
			tx.Exec(ctx, `delete from flutics.app_pins where user_id = $1`, userID)
			if err := s.deleteWorkspaceSubjectAccessGrants(ctx, tx, wsID, "user", userID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `delete from flutics.app_audience_members where subject_type = 'user' and subject_id = $1`, userID); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `delete from flutics.users where id = $1 and kind = 'external' and source = 'invite' and last_active_at is null`, userID)
			if err != nil {
				return err
			}
			userRemoved = tag.RowsAffected() > 0
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Audit(ctx, wsID, actorID, "", "external.invite_revoke", email, map[string]any{"user_id": userID, "user_removed": userRemoved})
	return nil
}

func (s *Service) ListExternalUsers(ctx context.Context, wsID string) ([]*ExternalUser, error) {
	rows, err := s.DB.Query(ctx, `select u.id from flutics.users u
		join flutics.workspace_external_members m on m.user_id = u.id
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
		eu := &ExternalUser{User: u}
		slugs, _ := s.externalUserAppSlugs(ctx, wsID, id)
		eu.AppSlugs = slugs
		out = append(out, eu)
	}
	return out, nil
}

func (s *Service) externalUserAppSlugs(ctx context.Context, wsID, userID string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select distinct a.slug from flutics.apps a
		join flutics.app_audience_members m on m.app_id = a.id
		where a.workspace_id = $1 and m.subject_type = 'user' and m.subject_id = $2`, wsID, userID)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for rows.Next() {
		var sl string
		rows.Scan(&sl)
		slugs = append(slugs, sl)
	}
	return slugs, rows.Err()
}

// ListExternalApps returns apps an external user may open in a workspace.
func (s *Service) ListExternalApps(ctx context.Context, wsID, userID string) ([]*AppInfo, error) {
	rows, err := s.DB.Query(ctx, appSelect+` where a.workspace_id = $1 and a.id in (
		select distinct am.app_id from flutics.app_audience_members am where am.subject_type = 'user' and am.subject_id = $2
		union
		select distinct am.app_id from flutics.app_audience_members am
			join flutics.group_members gm on am.subject_type = 'group' and gm.group_id = am.subject_id
		where gm.user_id = $2
		union
		select aud.app_id from flutics.app_audience aud where aud.mode = 'public' and aud.public_enabled
	) order by a.name`, wsID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AppInfo{}
	for rows.Next() {
		a := &AppInfo{}
		var mj []byte
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.WorkspaceSlug, &a.Kind, &a.Slug, &a.Name, &a.Description, &a.Category, &a.Color,
			&a.Version, &a.VersionID, &a.Toolchain, &a.PublishedAt, &a.CreatedBy, &a.OwnerName, &a.RepoURL, &mj); err != nil {
			return nil, err
		}
		m, err := manifest.FromJSON(mj)
		if err != nil {
			continue
		}
		aud, err := s.GetAppAudience(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if !s.externalMayAccessApp(ctx, a.ID, userID, m, aud) {
			continue
		}
		a.Tables, a.Queries, a.Actions = len(m.Tables), len(m.Queries), len(m.Actions)
		s.fillAppLinks(ctx, a)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Service) externalMayAccessApp(ctx context.Context, appID, userID string, m *manifest.Manifest, aud *AppAudience) bool {
	if !m.Access.External && !(m.Access.Public && aud.Mode == AudiencePublic && aud.PublicEnabled) {
		return false
	}
	if s.userInAudience(ctx, appID, userID) {
		return true
	}
	return aud.Mode == AudiencePublic && aud.PublicEnabled && m.Access.Public
}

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
	// Hook actions run for the signed-webhook identity and nobody else; that
	// identity runs nothing but hook actions.
	var hookAction bool
	if isAction {
		hookAction = m.Action(actionID) != nil && m.Action(actionID).Hook != nil
	}
	if hookAction != (id.Kind == IdentityHook) {
		return errf(403, "action %q is not available to this caller", actionID)
	}
	if hookAction {
		return nil
	}
	opID := actionID
	var allowExt, allowAnon bool
	if isAction {
		a := m.Action(actionID)
		if a == nil {
			return errf(404, "action %q not found", actionID)
		}
		allowExt, allowAnon = a.AllowExternal, a.AllowAnonymous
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
		if !allowAnon {
			if isAction {
				return errf(403, "action %q does not allow anonymous access", opID)
			}
			return errf(403, "query %q does not allow anonymous access", opID)
		}
		return nil
	}
	if ext {
		if !m.Access.External && !(aud.Mode == AudiencePublic && aud.PublicEnabled && m.Access.Public) {
			return errf(403, "this app does not allow external users")
		}
		if aud.Mode == AudienceInternal {
			return errf(403, "this app is internal only")
		}
		if !s.externalMayAccessApp(ctx, appID, userID, m, aud) {
			return errf(403, "you do not have access to this app")
		}
		if !allowExt {
			if isAction {
				return errf(403, "action %q does not allow external users", opID)
			}
			return errf(403, "query %q does not allow external users", opID)
		}
		return nil
	}
	return nil
}

// CheckTableAccess enforces per-table allow_external / allow_anonymous for non-internal
// callers, on reads as well as writes. Gating only writes would be a tenant-data leak the
// moment a generic table-read endpoint exists: an external identity would read every table
// in the app regardless of its flag, while queries stayed gated per query (MDW-122).
func CheckTableAccess(id *Identity, t *manifest.Table) error {
	if id.Kind == "" || id.Kind == "internal" {
		return nil
	}
	if id.Kind == "anonymous" {
		if !t.AllowAnonymous {
			return errf(403, "table %q does not allow anonymous access", t.Name)
		}
		return nil
	}
	if id.Kind == "external" && !t.AllowExternal {
		return errf(403, "table %q does not allow external access", t.Name)
	}
	return nil
}

// CanUseAppShell checks an external user may open an app iframe.
func (s *Service) CanUseAppShell(ctx context.Context, appID, userID string, m *manifest.Manifest) error {
	if !m.Access.External && !m.Access.Public {
		return errf(403, "this app does not allow external users")
	}
	aud, err := s.GetAppAudience(ctx, appID)
	if err != nil {
		return err
	}
	if aud.Mode == AudienceInternal {
		return errf(403, "this app is internal only")
	}
	if !s.externalMayAccessApp(ctx, appID, userID, m, aud) {
		return errf(403, "you do not have access to this app")
	}
	return nil
}

func (s *Service) userInAudience(ctx context.Context, appID, userID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(
		select 1 from flutics.app_audience_members where app_id = $1 and subject_type = 'user' and subject_id = $2
		union all
		select 1 from flutics.app_audience_members am join flutics.group_members gm on gm.group_id = am.subject_id
		where am.app_id = $1 and am.subject_type = 'group' and gm.user_id = $2)`, appID, userID).Scan(&ok)
	return ok
}

func (s *Service) LoadIdentityForUser(ctx context.Context, u *User, wsID string) (*Identity, error) {
	id := &Identity{UserID: u.ID, Email: u.Email, Name: u.Name, Kind: u.Kind, Groups: []string{}}
	if u.Kind == "" {
		id.Kind = "internal"
	}
	// A9 (spec §8g-3): a share recipient who is not a member of the operating
	// workspace runs as 'shared', never 'internal', so app RLS keyed on
	// current_user_kind()='internal' does not silently admit them. External
	// users keep their own kind and existing audience path untouched.
	if id.Kind == "internal" && !s.IsMember(ctx, wsID, u.ID) {
		id.Kind = "shared"
	}
	if u.Kind == "anonymous" {
		id.UserID = ""
		return id, nil
	}
	rows, err := s.DB.Query(ctx, `select g.name, g.slug from flutics.group_members gm join flutics.groups g on g.id = gm.group_id where gm.user_id = $1 and g.workspace_id = $2`, u.ID, wsID)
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

// IdentityHook is the Kind of a caller that proved possession of an action's
// hook secret. It has no user and may only run that app's hook actions.
const IdentityHook = "hook"

func HookIdentity() *Identity { return &Identity{Kind: IdentityHook, Groups: []string{}} }

func AnonymousIdentity() *Identity {
	return &Identity{Kind: "anonymous", Groups: []string{}}
}

func (s *Service) audienceForApp(ctx context.Context, appID string) (*AppAudience, error) {
	return s.GetAppAudience(ctx, appID)
}

func runtimeRateKey(ctx context.Context, id *Identity, appID, opID string) string {
	actor := id.UserID
	if id.Kind == "anonymous" || id.Kind == IdentityHook || actor == "" {
		actor = "anon:" + RequestMetaFrom(ctx).IP
	}
	return appID + ":" + opID + ":" + actor
}

// ExternalUserID returns whether the user is an external user.
func (s *Service) ExternalUserID(ctx context.Context, userID string) bool {
	u, err := s.GetUser(ctx, userID)
	return err == nil && u.Kind == "external"
}

// VerifyActionHook checks a signed inbound call to a hook action: the action
// must declare a hook, and sig must be a valid Flutics-Signature over the raw
// body made with the hook's secret (any v1 entry may match, for rotation).
// Every failure is the same opaque 401 so a caller cannot probe which actions
// or secrets exist.
func (s *Service) VerifyActionHook(ctx context.Context, appID, actionID, sig string, body []byte) error {
	deny := &Error{Status: 401, Msg: "invalid signature"}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	a := rt.M.Action(actionID)
	if a == nil || a.Hook == nil {
		return deny
	}
	secret, err := s.resolveAppSecret(ctx, rt, a.Hook.Secret, "hook-verify")
	if err != nil {
		if e, ok := AsError(err); ok && e.Code == codeSecretUnset {
			return deny // dormant until the operator sets the secret
		}
		return err
	}
	if secret == "" || auth.VerifyWebhook(secret, sig, body, 0) != nil {
		return deny
	}
	return nil
}
