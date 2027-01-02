package core

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

type User struct {
	ID           string     `json:"id"`
	OrgID        string     `json:"-"`
	Email        string     `json:"email"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	Status       string     `json:"status"`
	Source       string     `json:"source"`
	ExternalID   *string    `json:"external_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
	PasswordHash *string    `json:"-"`
	Groups       []Ref      `json:"groups"`
	Roles        []Ref      `json:"roles"`
}

type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Workspace struct {
	ID       string            `json:"id"`
	OrgID    string            `json:"-"`
	OrgName  string            `json:"org"`
	Slug     string            `json:"slug"`
	Name     string            `json:"name"`
	Members  int               `json:"members"`
	Groups   int               `json:"groups"`
	Apps     int               `json:"apps"`
	Perms    []string          `json:"permissions"`
	Branding WorkspaceBranding `json:"branding"`
	External bool              `json:"external,omitempty"`
}

type Group struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	Description string     `json:"description"`
	Source      string     `json:"source"`
	ExternalID  *string    `json:"external_id,omitempty"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
	Members     []Ref      `json:"members"`
	Roles       []Ref      `json:"roles"`
	Apps        []string   `json:"apps,omitempty"`
}

type Role struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
	Groups      int      `json:"groups"`
	Users       int      `json:"users"`
}

// Identity is the caller identity passed into app runtime sessions.
type Identity struct {
	UserID    string
	Email     string
	Name      string
	Kind      string   // internal | external | anonymous
	Groups    []string // lowercase group names and slugs in the workspace
	LinkToken string   // raw capability link from the public shell URL (anonymous only)
}

const userCols = `id, org_id, email, name, kind, status, source, external_id, created_at, last_active_at, password_hash`

func scanUser(row pgx.Row) (*User, error) {
	u := &User{}
	err := row.Scan(&u.ID, &u.OrgID, &u.Email, &u.Name, &u.Kind, &u.Status, &u.Source, &u.ExternalID, &u.CreatedAt, &u.LastActiveAt, &u.PasswordHash)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Service) GetUser(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `select `+userCols+` from flutics.users where id = $1`, id))
}

func (s *Service) FindUserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.DB.QueryRow(ctx, `select `+userCols+` from flutics.users where lower(email) = lower($1)`, strings.TrimSpace(email)))
}

// CreateUser inserts a user. Password may be empty (SSO/SCIM users).
func (s *Service) CreateUser(ctx context.Context, orgID, email, name, password, source string, externalID *string) (*User, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	if !strings.Contains(email, "@") || len(email) > 254 {
		return nil, errf(400, "a valid email is required")
	}
	var hash *string
	if password != "" {
		h, err := auth.HashPassword(ctx, password)
		if err != nil {
			if e, ok := AuthPasswordHTTPError(err); ok {
				return nil, e
			}
			return nil, errf(400, "%v", err)
		}
		hash = &h
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	u, err := scanUser(s.DB.QueryRow(ctx, `insert into flutics.users(org_id, email, name, password_hash, source, external_id)
		values ($1,$2,$3,$4,$5,$6) returning `+userCols, orgID, email, name, hash, source, externalID))
	if isUnique(err) {
		return nil, errf(409, "a user with this email already exists")
	}
	return u, err
}

func (s *Service) SetPassword(ctx context.Context, userID, password string) error {
	h, err := auth.HashPassword(ctx, password)
	if err != nil {
		if e, ok := AuthPasswordHTTPError(err); ok {
			return e
		}
		return errf(400, "%v", err)
	}
	_, err = s.DB.Exec(ctx, `update flutics.users set password_hash = $2 where id = $1`, userID, h)
	return err
}

// SetUserStatus suspends or reactivates a user. Suspension revokes sessions and tokens immediately.
// Clears directory_suspended so admin actions are not undone by directory sync.
func (s *Service) SetUserStatus(ctx context.Context, userID, status string) error {
	if status != "active" && status != "suspended" {
		return errf(400, "status must be active or suspended")
	}
	if status == "active" {
		if _, err := s.DB.Exec(ctx, `update flutics.users set status = $2, directory_suspended = false where id = $1`, userID, status); err != nil {
			return err
		}
		return s.afterUserStatusChange(ctx, userID, status)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.suspendUserInTx(ctx, tx, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.afterUserStatusChange(ctx, userID, status)
}

func (s *Service) afterUserStatusChange(ctx context.Context, userID, status string) error {
	if status == "suspended" {
		if err := s.RevokeUserAccess(ctx, userID); err != nil {
			slog.ErrorContext(ctx, "revoke user access on suspend", "user_id", userID, "err", err)
		}
	}
	return nil
}

func (s *Service) AddMember(ctx context.Context, wsID, userID, source string) error {
	if s.IsMember(ctx, wsID, userID) {
		return nil
	}
	if err := s.enforceWorkspaceUsersQuota(ctx, wsID); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.workspace_members(workspace_id, user_id, source, org_id)
		select $1, $2, $3, w.org_id from flutics.workspaces w where w.id = $1`, wsID, userID, source)
	return err
}

func (s *Service) IsMember(ctx context.Context, wsID, userID string) bool {
	var ok bool
	s.DB.QueryRow(ctx, `select exists(select 1 from flutics.workspace_members where workspace_id=$1 and user_id=$2)`, wsID, userID).Scan(&ok)
	return ok
}

// RemoveMember removes a user from a workspace, its groups and direct role bindings.
// Shares granted to the user on this workspace's folders/apps and the user's pins on
// this workspace's apps are deleted in the same transaction (spec §8g A10).
func (s *Service) RemoveMember(ctx context.Context, wsID, userID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.removeMemberTx(ctx, tx, wsID, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// removeMemberTx is RemoveMember inside a caller's transaction, so a
// deprovision can remove the membership and change the status atomically.
func (s *Service) removeMemberTx(ctx context.Context, tx pgx.Tx, wsID, userID string) error {
	ownersBefore, err := s.lockWorkspaceAndCountOwners(ctx, tx, wsID)
	if err != nil {
		return err
	}
	tx.Exec(ctx, `delete from flutics.group_members where user_id = $2 and group_id in (select id from flutics.groups where workspace_id = $1)`, wsID, userID)
	if err := s.deleteWorkspaceSubjectAccessGrants(ctx, tx, wsID, "user", userID); err != nil {
		return err
	}
	tx.Exec(ctx, `delete from flutics.role_bindings where workspace_id = $1 and subject_type = 'user' and subject_id = $2`, wsID, userID)
	tx.Exec(ctx, `delete from flutics.shares where subject_type = 'user' and subject_id = $2 and (
		folder_id in (select id from flutics.folders where workspace_id = $1)
		or app_id in (select id from flutics.apps where workspace_id = $1))`, wsID, userID)
	tx.Exec(ctx, `delete from flutics.app_pins where user_id = $2 and app_id in (select id from flutics.apps where workspace_id = $1)`, wsID, userID)
	tx.Exec(ctx, `update flutics.workspaces set shares_epoch = shares_epoch + 1, grants_epoch = grants_epoch + 1 where id = $1`, wsID)
	if err := s.revokeWorkspaceMemberTokens(ctx, tx, wsID, userID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `delete from flutics.workspace_members where workspace_id = $1 and user_id = $2`, wsID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return s.guardWorkspaceOwners(ctx, tx, wsID, ownersBefore)
}

// ListOrgUsers lists every user in an org, which is the directory an instance
// SCIM token provisions.
func (s *Service) ListOrgUsers(ctx context.Context, orgID string) ([]*User, error) {
	rows, err := s.DB.Query(ctx, `select `+userCols+` from flutics.users where org_id = $1 order by name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		u.Groups, u.Roles = []Ref{}, []Ref{}
		out = append(out, u)
	}
	return out, rows.Err()
}

// removeAllMembersTx deprovisions a person everywhere, for an instance SCIM
// token that has no single workspace to remove them from.
func (s *Service) removeAllMembersTx(ctx context.Context, tx pgx.Tx, userID string) error {
	rows, err := tx.Query(ctx, `select workspace_id::text from flutics.workspace_members where user_id = $1`, userID)
	if err != nil {
		return err
	}
	var wsIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		wsIDs = append(wsIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, wsID := range wsIDs {
		if err := s.removeMemberTx(ctx, tx, wsID, userID); err != nil && err != ErrNotFound {
			return err
		}
	}
	return nil
}

// ListMembers lists workspace members with their groups and direct roles.
func (s *Service) ListMembers(ctx context.Context, wsID string) ([]*User, error) {
	rows, err := s.DB.Query(ctx, `select `+prefixCols("u.", userCols)+` from flutics.users u
		join flutics.workspace_members m on m.user_id = u.id where m.workspace_id = $1 order by u.name`, wsID)
	if err != nil {
		return nil, err
	}
	users := []*User{}
	byID := map[string]*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		u.Groups, u.Roles = []Ref{}, []Ref{}
		users = append(users, u)
		byID[u.ID] = u
	}
	rows.Close()
	grows, err := s.DB.Query(ctx, `select gm.user_id, g.id, g.name from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
		where g.workspace_id = $1 order by g.name`, wsID)
	if err != nil {
		return nil, err
	}
	for grows.Next() {
		var uid string
		var r Ref
		grows.Scan(&uid, &r.ID, &r.Name)
		if u := byID[uid]; u != nil {
			u.Groups = append(u.Groups, r)
		}
	}
	grows.Close()
	var rrows pgx.Rows
	if s.Cfg.ReadAccessGrants() {
		rrows, err = s.DB.Query(ctx, `select ag.subject_id, r.id, r.name from flutics.access_grants ag join flutics.roles r on r.id = ag.role_id
			where ag.scope_type = 'workspace' and ag.scope_id = $1 and ag.subject_type = 'user' order by r.position`, wsID)
	} else {
		rrows, err = s.DB.Query(ctx, `select rb.subject_id, r.id, r.name from flutics.role_bindings rb join flutics.roles r on r.id = rb.role_id
			where rb.workspace_id = $1 and rb.subject_type = 'user' order by r.position`, wsID)
	}
	if err != nil {
		return nil, err
	}
	for rrows.Next() {
		var uid string
		var r Ref
		rrows.Scan(&uid, &r.ID, &r.Name)
		if u := byID[uid]; u != nil {
			u.Roles = append(u.Roles, r)
		}
	}
	rrows.Close()
	return users, nil
}

func prefixCols(p, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// ---- workspaces ----

func (s *Service) scanWorkspace(row pgx.Row) (*Workspace, error) {
	w := &Workspace{}
	var branding []byte
	err := row.Scan(&w.ID, &w.OrgID, &w.OrgName, &w.Slug, &w.Name, &w.Members, &w.Groups, &w.Apps, &branding)
	if noRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	w.Branding = brandingFromJSON(branding)
	return w, nil
}

const wsSelect = `select w.id, w.org_id, o.name, w.slug, w.name,
	(select count(*) from flutics.workspace_members m where m.workspace_id = w.id)::int,
	(select count(*) from flutics.groups g where g.workspace_id = w.id)::int,
	(select count(*) from flutics.apps a where a.workspace_id = w.id and a.current_version_id is not null)::int,
	w.branding
	from flutics.workspaces w join flutics.orgs o on o.id = w.org_id`

// GetWorkspace looks up a workspace by slug or id.
func (s *Service) GetWorkspace(ctx context.Context, slugOrID string) (*Workspace, error) {
	if uuidLike(slugOrID) {
		return s.scanWorkspace(s.DB.QueryRow(ctx, wsSelect+` where w.id = $1`, slugOrID))
	}
	return s.scanWorkspace(s.DB.QueryRow(ctx, wsSelect+` where w.slug = $1`, slugOrID))
}

func uuidLike(s string) bool { return len(s) == 36 && strings.Count(s, "-") == 4 }

// ValidUUID reports whether s looks like a UUID (syntax only).
func ValidUUID(s string) bool { return uuidLike(s) }

// ListUserWorkspaces returns workspaces the user belongs to (internal or external), with permissions.
func (s *Service) ListUserWorkspaces(ctx context.Context, userID string) ([]*Workspace, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	var q string
	if u.Kind == "external" {
		q = wsSelect + ` where w.id in (select workspace_id from flutics.workspace_external_members where user_id = $1) order by w.name`
	} else {
		q = wsSelect + ` where w.id in (select workspace_id from flutics.workspace_members where user_id = $1) order by w.name`
	}
	rows, err := s.DB.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	out := []*Workspace{}
	for rows.Next() {
		w, err := s.scanWorkspace(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		if u.Kind == "external" {
			w.External = true
		}
		out = append(out, w)
	}
	rows.Close()
	seen := map[string]bool{}
	for _, w := range out {
		seen[w.ID] = true
		if w.External {
			w.Perms = []string{}
			continue
		}
		p, err := rbac.Effective(ctx, s.DB, userID, w.ID)
		if err != nil {
			return nil, err
		}
		w.Perms = p.List()
	}
	if u.Kind != "external" {
		srows, err := s.DB.Query(ctx, `select distinct coalesce(a.workspace_id, fo.workspace_id)
			from flutics.shares sh
			left join flutics.apps a on a.id = sh.app_id
			left join flutics.folders fo on fo.id = sh.folder_id
			where sh.subject_type in ('user','group','workspace','team')
			  and coalesce(a.workspace_id, fo.workspace_id) is not null
			  and (`+subjectMatchSQL(`sh`)+`)`, userID)
		if err != nil {
			return nil, err
		}
		for srows.Next() {
			var wsID string
			if err := srows.Scan(&wsID); err != nil {
				srows.Close()
				return nil, err
			}
			if seen[wsID] {
				continue
			}
			seen[wsID] = true
			w, err := s.GetWorkspace(ctx, wsID)
			if err != nil {
				srows.Close()
				return nil, err
			}
			w.Perms = []string{}
			out = append(out, w)
		}
		srows.Close()
		slices.SortFunc(out, func(a, b *Workspace) int { return strings.Compare(a.Name, b.Name) })
	}
	return out, nil
}

// CanCreateWorkspace: workspaces:create is evaluated at org level (any workspace grants it).
func (s *Service) CanCreateWorkspace(ctx context.Context, userID string) bool {
	ws, err := s.ListUserWorkspaces(ctx, userID)
	if err != nil {
		return false
	}
	for _, w := range ws {
		for _, p := range w.Perms {
			if p == rbac.WorkspacesCreate {
				return true
			}
		}
	}
	return false
}

// CreateWorkspace creates a workspace and makes the creator its Owner.
func (s *Service) CreateWorkspace(ctx context.Context, orgID, name, slug, creatorID string) (*Workspace, error) {
	if slug == "" {
		slug = Slugify(name)
	}
	if strings.TrimSpace(name) == "" || !wsSlugRe.MatchString(slug) {
		return nil, errf(400, "name and a valid slug are required")
	}
	if err := s.enforceOrgWorkspacesQuota(ctx, orgID); err != nil {
		return nil, err
	}
	var id string
	err := s.DB.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name, created_by) values ($1,$2,$3,$4) returning id`, orgID, slug, name, nullable(creatorID)).Scan(&id)
	if isUnique(err) {
		return nil, errf(409, "a workspace with this slug already exists")
	}
	if err != nil {
		return nil, err
	}
	if creatorID != "" {
		if err := s.AddMember(ctx, id, creatorID, "local"); err != nil {
			return nil, err
		}
		if err := s.BindRole(ctx, id, s.BuiltinRoleID(ctx, "Owner"), "user", creatorID); err != nil {
			return nil, err
		}
	}
	return s.GetWorkspace(ctx, id)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Service) RenameWorkspace(ctx context.Context, wsID, name string) error {
	if strings.TrimSpace(name) == "" {
		return errf(400, "name is required")
	}
	_, err := s.DB.Exec(ctx, `update flutics.workspaces set name = $2 where id = $1`, wsID, strings.TrimSpace(name))
	return err
}

// DeleteWorkspace drops the workspace, its apps' schemas and roles.
func (s *Service) DeleteWorkspace(ctx context.Context, wsID string) error {
	rows, err := s.DB.Query(ctx, `select id from flutics.apps where workspace_id = $1`, wsID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	// Refuse before deleting anything, so a blocked workspace is left intact.
	var blockers []string
	if err := s.DB.QueryRow(ctx, `select coalesce(array_agg(distinct e.slug || ' <- ' || i.slug), '{}')
		from flutics.app_imports x
		join flutics.apps e on e.id = x.exporter_app_id and e.workspace_id = $1
		join flutics.apps i on i.id = x.importer_app_id and i.workspace_id <> $1`, wsID).Scan(&blockers); err != nil {
		return err
	}
	if len(blockers) > 0 {
		return errf(409, "apps are imported from other workspaces: %s", strings.Join(blockers, ", "))
	}
	for _, id := range ids {
		if err := s.deleteApp(ctx, id, false); err != nil {
			return err
		}
	}
	if err := s.deleteWorkspaceScopeAccessGrants(ctx, s.DB, wsID); err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `delete from flutics.workspaces where id = $1`, wsID)
	return err
}

// ---- roles ----

func (s *Service) BuiltinRoleID(ctx context.Context, name string) string {
	var id string
	s.DB.QueryRow(ctx, `select id from flutics.roles where workspace_id is null and lower(name) = lower($1)`, name).Scan(&id)
	return id
}

func (s *Service) BindRole(ctx context.Context, wsID, roleID, subjectType, subjectID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if !s.Cfg.WriteAccessGrantsOnly() {
		if _, err := tx.Exec(ctx, `insert into flutics.role_bindings(workspace_id, role_id, subject_type, subject_id, org_id)
			select $1, $2, $3, $4, w.org_id from flutics.workspaces w where w.id = $1
			on conflict do nothing`,
			wsID, roleID, subjectType, subjectID); err != nil {
			return err
		}
	}
	if s.Cfg.DualWriteAccessGrants() || s.Cfg.WriteAccessGrantsOnly() {
		if err := s.mirrorWorkspaceRoleBinding(ctx, tx, wsID, subjectType, subjectID, roleID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ListRoles returns built-in roles plus the workspace's custom roles.
func (s *Service) ListRoles(ctx context.Context, wsID string) ([]*Role, error) {
	rows, err := s.DB.Query(ctx, `select r.id, r.name, r.description, r.builtin,
		coalesce((select array_agg(permission order by permission) from flutics.role_permissions rp where rp.role_id = r.id), '{}'),
		(select count(*) from flutics.role_bindings b where b.role_id = r.id and b.workspace_id = $1 and b.subject_type='group')::int,
		(select count(*) from flutics.role_bindings b where b.role_id = r.id and b.workspace_id = $1 and b.subject_type='user')::int
		from flutics.roles r
		join flutics.workspaces w on w.id = $1
		where r.org_id = w.org_id and (r.workspace_id is null or r.workspace_id = $1)
		order by r.builtin desc, r.position, r.name`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Role{}
	for rows.Next() {
		r := &Role{}
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Builtin, &r.Permissions, &r.Groups, &r.Users); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func validPerms(perms []string) error {
	for _, p := range perms {
		if !rbac.Valid(p) {
			return errf(400, "unknown permission %q", p)
		}
	}
	return nil
}

func (s *Service) CreateRole(ctx context.Context, wsID, name, desc string, perms []string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errf(400, "name is required")
	}
	if err := validPerms(perms); err != nil {
		return "", err
	}
	var id string
	err := s.DB.QueryRow(ctx, `insert into flutics.roles(org_id, workspace_id, name, description)
		select w.org_id, null, $2, $3 from flutics.workspaces w where w.id = $1 returning id`,
		wsID, strings.TrimSpace(name), desc).Scan(&id)
	if isUnique(err) {
		return "", errf(409, "a role with this name already exists")
	}
	if err != nil {
		return "", err
	}
	if err := s.setRolePerms(ctx, id, perms); err != nil {
		return "", err
	}
	_ = s.bumpOrgGrantsEpoch(ctx)
	return id, nil
}

func (s *Service) rejectOrgScopedRoleMutation(ctx context.Context, roleID string) error {
	var ws *string
	var builtin bool
	err := s.DB.QueryRow(ctx, `select workspace_id, builtin from flutics.roles where id = $1`, roleID).Scan(&ws, &builtin)
	if noRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !builtin && ws == nil {
		return errf(400, "org-scoped roles are managed under /api/v1/org/roles")
	}
	return nil
}

func (s *Service) roleInWorkspace(ctx context.Context, wsID, roleID string) (builtin bool, err error) {
	var roleWs *string
	var roleOrg, wsOrg string
	err = s.DB.QueryRow(ctx, `select r.workspace_id, r.builtin, r.org_id, w.org_id
		from flutics.roles r, flutics.workspaces w where r.id = $1 and w.id = $2`,
		roleID, wsID).Scan(&roleWs, &builtin, &roleOrg, &wsOrg)
	if noRows(err) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if roleOrg != wsOrg || (roleWs != nil && *roleWs != wsID) {
		return false, ErrNotFound
	}
	return builtin, nil
}

func (s *Service) UpdateRole(ctx context.Context, wsID, roleID string, name, desc *string, perms []string) error {
	builtin, err := s.roleInWorkspace(ctx, wsID, roleID)
	if err != nil {
		return err
	}
	if builtin {
		return errf(400, "built-in roles cannot be changed; create a custom role instead")
	}
	if err := s.rejectOrgScopedRoleMutation(ctx, roleID); err != nil {
		return err
	}
	if name != nil {
		if _, err := s.DB.Exec(ctx, `update flutics.roles set name = $2 where id = $1`, roleID, strings.TrimSpace(*name)); err != nil {
			if isUnique(err) {
				return errf(409, "a role with this name already exists")
			}
			return err
		}
	}
	if desc != nil {
		s.DB.Exec(ctx, `update flutics.roles set description = $2 where id = $1`, roleID, *desc)
	}
	if perms != nil {
		if err := validPerms(perms); err != nil {
			return err
		}
		return s.setRolePerms(ctx, roleID, perms)
	}
	return nil
}

func (s *Service) setRolePerms(ctx context.Context, roleID string, perms []string) error {
	var roleOrg string
	if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.roles where id = $1`, roleID).Scan(&roleOrg); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `delete from flutics.role_permissions where role_id = $1`, roleID); err != nil {
		return err
	}
	for _, p := range perms {
		if _, err := s.DB.Exec(ctx, `insert into flutics.role_permissions(org_id, role_id, permission) values ($1,$2,$3) on conflict do nothing`, roleOrg, roleID, p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) DeleteRole(ctx context.Context, wsID, roleID string) error {
	builtin, err := s.roleInWorkspace(ctx, wsID, roleID)
	if err != nil {
		return err
	}
	if builtin {
		return errf(400, "built-in roles cannot be deleted")
	}
	if err := s.rejectOrgScopedRoleMutation(ctx, roleID); err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `delete from flutics.roles where id = $1`, roleID)
	return err
}

// SetSubjectRoles replaces the roles bound to a user or group in a workspace.
func (s *Service) SetSubjectRoles(ctx context.Context, wsID, subjectType, subjectID string, roleIDs []string) error {
	if subjectType == "user" {
		u, err := s.GetUser(ctx, subjectID)
		if err == nil && u.Kind == "external" {
			return errf(400, "external users cannot have workspace roles")
		}
	}
	for _, r := range roleIDs {
		if _, err := s.roleInWorkspace(ctx, wsID, r); err != nil {
			return errf(400, "unknown role %s", r)
		}
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ownersBefore, err := s.lockWorkspaceAndCountOwners(ctx, tx, wsID)
	if err != nil {
		return err
	}
	if !s.Cfg.WriteAccessGrantsOnly() {
		if _, err := tx.Exec(ctx, `delete from flutics.role_bindings where workspace_id = $1 and subject_type = $2 and subject_id = $3`, wsID, subjectType, subjectID); err != nil {
			return err
		}
		for _, r := range roleIDs {
			if _, err := tx.Exec(ctx, `insert into flutics.role_bindings(workspace_id, role_id, subject_type, subject_id, org_id)
				select $1, $2, $3, $4, w.org_id from flutics.workspaces w where w.id = $1 on conflict do nothing`,
				wsID, r, subjectType, subjectID); err != nil {
				return err
			}
		}
	}
	if s.Cfg.DualWriteAccessGrants() || s.Cfg.WriteAccessGrantsOnly() {
		if err := s.syncWorkspaceSubjectAccessGrants(ctx, tx, wsID, subjectType, subjectID, roleIDs); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `update flutics.workspaces set grants_epoch = grants_epoch + 1 where id = $1`, wsID); err != nil {
		return err
	}
	if err := s.guardWorkspaceOwners(ctx, tx, wsID, ownersBefore); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ---- groups ----

// ListGroups returns the workspace's groups with members and roles.
func (s *Service) ListGroups(ctx context.Context, wsID string) ([]*Group, error) {
	rows, err := s.DB.Query(ctx, `select id, workspace_id, name, slug, description, source, external_id, synced_at from flutics.groups where workspace_id = $1 order by name`, wsID)
	if err != nil {
		return nil, err
	}
	out := []*Group{}
	byID := map[string]*Group{}
	for rows.Next() {
		g := &Group{Members: []Ref{}, Roles: []Ref{}}
		if err := rows.Scan(&g.ID, &g.WorkspaceID, &g.Name, &g.Slug, &g.Description, &g.Source, &g.ExternalID, &g.SyncedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
		byID[g.ID] = g
	}
	rows.Close()
	mrows, err := s.DB.Query(ctx, `select gm.group_id, u.id, u.name from flutics.group_members gm join flutics.users u on u.id = gm.user_id
		join flutics.groups g on g.id = gm.group_id where g.workspace_id = $1 order by u.name`, wsID)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		var gid string
		var r Ref
		mrows.Scan(&gid, &r.ID, &r.Name)
		if g := byID[gid]; g != nil {
			g.Members = append(g.Members, r)
		}
	}
	mrows.Close()
	var rrows pgx.Rows
	if s.Cfg.ReadAccessGrants() {
		rrows, err = s.DB.Query(ctx, `select gb.group_id, r.id, r.name from (
			select subject_id::text as group_id, role_id from flutics.access_grants
			where scope_type = 'workspace' and scope_id = $1 and subject_type = 'group'
			union all
			select g.id::text, ag.role_id from flutics.access_grants ag
			join flutics.org_groups og on og.id = ag.subject_id
			join flutics.groups g on g.workspace_id = $1 and g.org_id = og.org_id and g.slug = og.slug
			where ag.scope_type = 'workspace' and ag.scope_id = $1 and ag.subject_type = 'org_group'
		) gb join flutics.roles r on r.id = gb.role_id order by r.position, r.name`, wsID)
	} else {
		rrows, err = s.DB.Query(ctx, `select rb.subject_id, r.id, r.name from flutics.role_bindings rb join flutics.roles r on r.id = rb.role_id
			where rb.workspace_id = $1 and rb.subject_type = 'group' order by r.position, r.name`, wsID)
	}
	if err != nil {
		return nil, err
	}
	for rrows.Next() {
		var gid string
		var r Ref
		rrows.Scan(&gid, &r.ID, &r.Name)
		if g := byID[gid]; g != nil {
			g.Roles = append(g.Roles, r)
		}
	}
	rrows.Close()
	if err := s.attachDeclaredAppsToGroups(ctx, wsID, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Service) attachDeclaredAppsToGroups(ctx context.Context, wsID string, gs []*Group) error {
	if len(gs) == 0 {
		return nil
	}
	bySlug := make(map[string]*Group, len(gs))
	byNameLower := make(map[string]*Group, len(gs))
	for _, g := range gs {
		bySlug[g.Slug] = g
		byNameLower[strings.ToLower(g.Name)] = g
	}
	rows, err := s.DB.Query(ctx, `select a.name, v.manifest->'groups' from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.workspace_id = $1 and a.kind = 'app' and jsonb_typeof(v.manifest->'groups') = 'array'
		order by a.name`, wsID)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := make(map[string]map[string]bool)
	for rows.Next() {
		var appName string
		var raw []byte
		if err := rows.Scan(&appName, &raw); err != nil {
			return err
		}
		var decls []manifest.GroupDecl
		if err := json.Unmarshal(raw, &decls); err != nil {
			return err
		}
		for _, d := range decls {
			var g *Group
			if slug := manifest.DeclaredGroupSlug(d.Name); slug != "" {
				g = bySlug[slug]
			}
			if g == nil {
				g = byNameLower[strings.ToLower(strings.TrimSpace(d.Name))]
			}
			if g == nil {
				continue
			}
			if seen[g.ID] == nil {
				seen[g.ID] = map[string]bool{}
			}
			if seen[g.ID][appName] {
				continue
			}
			seen[g.ID][appName] = true
			g.Apps = append(g.Apps, appName)
		}
	}
	return rows.Err()
}

func (s *Service) GetGroup(ctx context.Context, wsID, groupID string) (*Group, error) {
	gs, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, g := range gs {
		if g.ID == groupID {
			return g, nil
		}
	}
	return nil, ErrNotFound
}

// EnsureSCIMGroup links or creates a workspace group for SCIM provisioning: matches
// external_id first, then case-insensitive name among local and scim groups.
func (s *Service) EnsureSCIMGroup(ctx context.Context, wsID, name string, externalID *string) (*Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "name is required")
	}
	gs, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return nil, err
	}
	ext := ""
	if externalID != nil {
		ext = *externalID
	}
	scimLinkable := func(g *Group) bool {
		return g.Source == "local" || g.Source == "scim"
	}
	if ext != "" {
		for _, g := range gs {
			if g.ExternalID != nil && *g.ExternalID == ext && scimLinkable(g) {
				if err := s.linkGroupForSCIM(ctx, g.ID, externalID); err != nil {
					return nil, err
				}
				_ = s.MirrorWorkspaceGroupToOrg(ctx, wsID, g.ID)
				return s.GetGroup(ctx, wsID, g.ID)
			}
		}
	}
	for _, g := range gs {
		if scimLinkable(g) && strings.EqualFold(g.Name, name) {
			if err := s.linkGroupForSCIM(ctx, g.ID, externalID); err != nil {
				return nil, err
			}
			_ = s.MirrorWorkspaceGroupToOrg(ctx, wsID, g.ID)
			return s.GetGroup(ctx, wsID, g.ID)
		}
	}
	return s.CreateGroup(ctx, wsID, name, "", "scim", externalID)
}

func (s *Service) linkGroupForSCIM(ctx context.Context, groupID string, externalID *string) error {
	ext := ""
	if externalID != nil {
		ext = *externalID
	}
	_, err := s.DB.Exec(ctx, `update flutics.groups set source = 'scim', external_id = coalesce(nullif($2, ''), external_id), synced_at = now() where id = $1 and source in ('local','scim')`, groupID, ext)
	return err
}

func (s *Service) CreateGroup(ctx context.Context, wsID, name, desc, source string, externalID *string) (*Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "name is required")
	}
	var id string
	err := s.DB.QueryRow(ctx, `insert into flutics.groups(workspace_id, org_id, name, slug, description, source, external_id, synced_at)
		select $1, w.org_id, $2, $3, $4, $5, $6, case when $5 in ('scim','oidc','google') then now() end
		from flutics.workspaces w where w.id = $1 returning id`, wsID, name, Slugify(name), desc, source, externalID).Scan(&id)
	if isUnique(err) {
		return nil, errf(409, "a group with this name already exists")
	}
	if err != nil {
		return nil, err
	}
	if source != "local" {
		_ = s.MirrorWorkspaceGroupToOrg(ctx, wsID, id)
	}
	return s.GetGroup(ctx, wsID, id)
}

func (s *Service) UpdateGroup(ctx context.Context, wsID, groupID string, name, desc *string) error {
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return errf(400, "name is required")
		}
		if _, err := s.DB.Exec(ctx, `update flutics.groups set name = $3, slug = $4 where id = $1 and workspace_id = $2`, groupID, wsID, n, Slugify(n)); err != nil {
			if isUnique(err) {
				return errf(409, "a group with this name already exists")
			}
			return err
		}
	}
	if desc != nil {
		s.DB.Exec(ctx, `update flutics.groups set description = $3 where id = $1 and workspace_id = $2`, groupID, wsID, *desc)
	}
	return nil
}

func (s *Service) DeleteGroup(ctx context.Context, wsID, groupID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var exists bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from flutics.groups where id = $1 and workspace_id = $2)`, groupID, wsID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	ownersBefore, err := s.lockWorkspaceAndCountOwners(ctx, tx, wsID)
	if err != nil {
		return err
	}
	if err := s.deleteWorkspaceSubjectAccessGrants(ctx, tx, wsID, "group", groupID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.role_bindings where subject_type='group' and subject_id = $1`, groupID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `delete from flutics.groups where id = $1 and workspace_id = $2`, groupID, wsID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := s.guardWorkspaceOwners(ctx, tx, wsID, ownersBefore); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetGroupMembers replaces a group's members; new members join the workspace unless skipWorkspaceJoin is true.
func (s *Service) SetGroupMembers(ctx context.Context, wsID, groupID string, userIDs []string, skipWorkspaceJoin ...bool) error {
	noJoin := len(skipWorkspaceJoin) > 0 && skipWorkspaceJoin[0]
	return s.setGroupMembers(ctx, wsID, groupID, userIDs, noJoin)
}

func (s *Service) setGroupMembers(ctx context.Context, wsID, groupID string, userIDs []string, skipWorkspaceJoin bool) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ownersBefore, err := s.lockWorkspaceAndCountOwners(ctx, tx, wsID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `delete from flutics.group_members where group_id = $1`, groupID); err != nil {
		return err
	}
	for _, u := range userIDs {
		if skipWorkspaceJoin {
			var inWS bool
			if err := tx.QueryRow(ctx, `select exists(select 1 from flutics.workspace_members where workspace_id = $1 and user_id = $2)`, wsID, u).Scan(&inWS); err != nil {
				return err
			}
			if !inWS {
				continue
			}
		} else if _, err := tx.Exec(ctx, `insert into flutics.workspace_members(workspace_id, user_id, source, org_id)
			select $1, $2, 'local', w.org_id from flutics.workspaces w where w.id = $1 on conflict do nothing`, wsID, u); err != nil {
			return errf(400, "unknown user %s", u)
		}
		if _, err := tx.Exec(ctx, `insert into flutics.group_members(group_id, user_id, org_id)
			select $1, $2, g.org_id from flutics.groups g where g.id = $1 on conflict do nothing`, groupID, u); err != nil {
			return err
		}
	}
	if err := s.guardWorkspaceOwners(ctx, tx, wsID, ownersBefore); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.MirrorWorkspaceGroupToOrg(ctx, wsID, groupID)
}

func (s *Service) AddGroupMember(ctx context.Context, wsID, groupID, userID string) error {
	if err := s.AddMember(ctx, wsID, userID, "local"); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.group_members(group_id, user_id, org_id)
		select $1, $2, g.org_id from flutics.groups g where g.id = $1 on conflict do nothing`, groupID, userID)
	if err != nil {
		return err
	}
	return s.MirrorWorkspaceGroupToOrg(ctx, wsID, groupID)
}

func (s *Service) RemoveGroupMember(ctx context.Context, groupID, userID string) error {
	var wsID string
	if err := s.DB.QueryRow(ctx, `select workspace_id::text from flutics.groups where id = $1`, groupID).Scan(&wsID); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `delete from flutics.group_members where group_id = $1 and user_id = $2`, groupID, userID); err != nil {
		return err
	}
	return s.MirrorWorkspaceGroupToOrg(ctx, wsID, groupID)
}

// LoadIdentity builds the runtime identity (groups by lowercase name and slug).
func (s *Service) LoadIdentity(ctx context.Context, userID, wsID string) (*Identity, error) {
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return s.LoadIdentityForUser(ctx, u, wsID)
}

// DefaultOrgID returns the deployment's organization.
func (s *Service) DefaultOrgID(ctx context.Context) (string, error) {
	var id string
	err := s.DB.QueryRow(ctx, `select id from flutics.orgs order by created_at limit 1`).Scan(&id)
	if noRows(err) {
		err = s.DB.QueryRow(ctx, `insert into flutics.orgs(slug, name) values ('default', 'Default') returning id`).Scan(&id)
	}
	return id, err
}
