// Package rbac defines workspace-scoped permissions, the built-in roles and
// effective-permission resolution (union of roles bound to a user and to their groups).
package rbac

import (
	"context"
	"sort"

	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AppsCreate       = "apps:create"
	AppsRead         = "apps:read"
	AppsUpdate       = "apps:update"
	AppsDelete       = "apps:delete"
	AppsExecute      = "apps:execute" // run actions (Viewers can only run read queries)
	WorkspacesCreate = "workspaces:create"
	WorkspacesRead   = "workspaces:read"
	WorkspacesUpdate = "workspaces:update"
	WorkspacesDelete = "workspaces:delete"
	GroupsCreate     = "groups:create"
	GroupsRead       = "groups:read"
	GroupsUpdate     = "groups:update"
	GroupsDelete     = "groups:delete"
	UsersCreate      = "users:create"
	UsersRead        = "users:read"
	UsersUpdate      = "users:update"
	UsersDelete      = "users:delete"

	ConnectionsView   = "connections:view"
	ConnectionsUse    = "connections:use"
	ConnectionsManage = "connections:manage"

	BillingView   = "billing:view"
	BillingManage = "billing:manage"
)

// InstanceAdmin is an instance-wide scope a service token may carry. It is
// deliberately absent from Catalog: no workspace role may ever hold it, so it
// must not appear in the role matrix.
const InstanceAdmin = "instance:admin"

// InstanceScopes are the scopes only an instance service token may hold.
var InstanceScopes = []string{InstanceAdmin}

// ValidScope reports whether p may be stored on a token: any workspace
// permission, or an instance scope.
func ValidScope(p string) bool { return p == InstanceAdmin || Valid(p) }

// PermGroup is a display group for the roles matrix.
type PermGroup struct {
	Group string   `json:"group"`
	Perms []string `json:"permissions"`
}

// Catalog groups permissions for display.
var Catalog = []PermGroup{
	{"Apps", []string{AppsCreate, AppsRead, AppsUpdate, AppsDelete, AppsExecute}},
	{"Workspaces", []string{WorkspacesCreate, WorkspacesRead, WorkspacesUpdate, WorkspacesDelete}},
	{"Groups", []string{GroupsCreate, GroupsRead, GroupsUpdate, GroupsDelete}},
	{"Users", []string{UsersCreate, UsersRead, UsersUpdate, UsersDelete}},
	{"Connections", []string{ConnectionsView, ConnectionsUse, ConnectionsManage}},
	{"Billing", []string{BillingView, BillingManage}},
}

// All permissions.
func All() []string {
	out := []string{}
	for _, g := range Catalog {
		out = append(out, g.Perms...)
	}
	return out
}

// Valid reports whether p is a known permission.
func Valid(p string) bool {
	for _, x := range All() {
		if x == p {
			return true
		}
	}
	return false
}

func except(skip ...string) []string {
	out := []string{}
	for _, p := range All() {
		keep := true
		for _, s := range skip {
			if s == p {
				keep = false
			}
		}
		if keep {
			out = append(out, p)
		}
	}
	return out
}

// BuiltinRole describes a built-in role.
type BuiltinRole struct {
	Name        string
	Description string
	Perms       []string
}

// Builtin roles. Builders may delete only apps they own (enforced in the handler).
var Builtin = []BuiltinRole{
	{"Owner", "Full control of the workspace", All()},
	{"Admin", "Manage apps, users, groups and settings", append(except(WorkspacesCreate, WorkspacesDelete, BillingManage), ConnectionsView, ConnectionsUse, ConnectionsManage, BillingView)},
	{"Builder", "Create and publish apps", []string{AppsCreate, AppsRead, AppsUpdate, AppsDelete, AppsExecute, WorkspacesRead, GroupsRead, UsersRead}},
	{"Member", "Use apps", []string{AppsRead, AppsExecute, WorkspacesRead, GroupsRead, UsersRead}},
	{"Viewer", "Read-only access to apps", []string{AppsRead, WorkspacesRead}},
}

// Set is a set of permissions.
type Set map[string]bool

func (s Set) Has(p string) bool { return s[p] }

func (s Set) List() []string {
	out := make([]string, 0, len(s))
	for p := range s {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Intersect restricts s to the given scopes ("*" keeps everything).
func (s Set) Intersect(scopes []string) Set {
	for _, sc := range scopes {
		if sc == "*" {
			return s
		}
	}
	out := Set{}
	for _, sc := range scopes {
		if s[sc] {
			out[sc] = true
		}
	}
	return out
}

// Querier is satisfied by pgxpool.Pool, pgx.Conn and pgx.Tx.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Effective returns the user's permissions in a workspace. Non-members and
// suspended users get an empty set.
func Effective(ctx context.Context, db Querier, userID, workspaceID string) (Set, error) {
	return EffectiveInFolder(ctx, db, userID, workspaceID, nil)
}

// EffectiveInFolder includes folder-scoped access_grants when folderID is set (grants v2 read/write only).
func EffectiveInFolder(ctx context.Context, db Querier, userID, workspaceID string, folderID *string) (Set, error) {
	if useAccessGrantsRead() {
		fid := ""
		if folderID != nil {
			fid = *folderID
		}
		return effectiveCached(ctx, db, userID, workspaceID, fid, effectiveFromAccessGrantsScoped)
	}
	return effectiveFromRoleBindings(ctx, db, userID, workspaceID)
}

func effectiveFromRoleBindings(ctx context.Context, db Querier, userID, workspaceID string) (Set, error) {
	rows, err := db.Query(ctx, `
		select distinct rp.permission
		from flutics.role_bindings rb
		join flutics.role_permissions rp on rp.role_id = rb.role_id
		join flutics.workspace_members wm on wm.workspace_id = rb.workspace_id and wm.user_id = $1
		join flutics.users u on u.id = $1 and u.status = 'active'
		where rb.workspace_id = $2 and (
		  (rb.subject_type = 'user' and rb.subject_id = $1) or
		  (rb.subject_type = 'group' and rb.subject_id in (
		     select gm.group_id from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
		     where gm.user_id = $1 and g.workspace_id = $2)))`, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := Set{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		s[p] = true
	}
	return s, rows.Err()
}

func builtinOrgID(ctx context.Context) string {
	if id, ok := org.FromContext(ctx); ok && id != (org.ID{}) {
		return id.String()
	}
	return org.DefaultID.String()
}

// EnsureBuiltins creates or refreshes the built-in roles (workspace_id null).
func EnsureBuiltins(ctx context.Context, db Querier) error {
	oid := builtinOrgID(ctx)
	for i, r := range Builtin {
		var id string
		err := db.QueryRow(ctx, `select id from flutics.roles where workspace_id is null and lower(name) = lower($1) and org_id = $2`, r.Name, oid).Scan(&id)
		if err == pgx.ErrNoRows {
			err = db.QueryRow(ctx, `insert into flutics.roles(org_id, name, description, builtin, position) values ($1,$2,$3,true,$4) returning id`, oid, r.Name, r.Description, i).Scan(&id)
		}
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `delete from flutics.role_permissions where role_id = $1 and permission <> all($2)`, id, r.Perms); err != nil {
			return err
		}
		for _, p := range r.Perms {
			if _, err := db.Exec(ctx, `insert into flutics.role_permissions(org_id, role_id, permission) values ($1,$2,$3) on conflict do nothing`, oid, id, p); err != nil {
				return err
			}
		}
	}
	return nil
}
