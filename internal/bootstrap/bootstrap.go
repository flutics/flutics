// Package bootstrap creates the first org, workspace and Owner user on an empty database.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5"
)

// Options configure the one-time admin bootstrap (no demo apps or seed data).
type Options struct {
	Email     string
	Password  string
	OrgName   string // display name; slug derived when OrgSlug empty
	OrgSlug   string
	Workspace string // display name; slug derived when WorkspaceSlug empty
	WsSlug    string
}

// Run creates org, workspace and Owner when flutics.users is empty. It is a no-op
// when any user already exists or when email/password are missing.
func Run(ctx context.Context, s *core.Service, opt Options) error {
	email := strings.TrimSpace(opt.Email)
	password := strings.TrimSpace(opt.Password)
	if email == "" || password == "" {
		return nil
	}
	var hasUsers bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.users)`).Scan(&hasUsers); err != nil {
		return err
	}
	if hasUsers {
		return nil
	}

	orgName, _, wsName, wsSlug, err := resolveNames(opt)
	if err != nil {
		return err
	}
	if err := validateBootstrap(email, password, wsName, wsSlug); err != nil {
		return err
	}
	pwdHash, err := auth.HashPassword(ctx, password)
	if err != nil {
		return err
	}

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	orgID, err := ensureOrg(ctx, tx, orgName)
	if err != nil {
		return fmt.Errorf("bootstrap org: %w", err)
	}
	// The app role is subject to RLS; scope this transaction to the new org so the user, workspace and bindings insert.
	if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, orgID); err != nil {
		return fmt.Errorf("bootstrap org scope: %w", err)
	}
	oid, err := org.ParseID(orgID)
	if err != nil {
		return err
	}
	if err := rbac.EnsureBuiltins(org.WithContext(ctx, oid), tx); err != nil {
		return err
	}
	userID, err := ensureBootstrapUser(ctx, tx, orgID, email, pwdHash)
	if err != nil {
		return fmt.Errorf("bootstrap user: %w", err)
	}
	wsID, err := ensureWorkspace(ctx, tx, orgID, wsName, wsSlug, userID)
	if err != nil {
		return fmt.Errorf("bootstrap workspace: %w", err)
	}
	if err := ensureMember(ctx, tx, orgID, wsID, userID); err != nil {
		return err
	}
	var ownerRoleID string
	if err := tx.QueryRow(ctx, `select id from flutics.roles where workspace_id is null and org_id = $1 and lower(name) = 'owner'`, orgID).Scan(&ownerRoleID); err != nil {
		return err
	}
	if err := bindRole(ctx, s, tx, orgID, wsID, ownerRoleID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.users set is_instance_admin = true where id = $1`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func resolveNames(opt Options) (orgName, orgSlug, wsName, wsSlug string, err error) {
	orgName = strings.TrimSpace(opt.OrgName)
	if orgName == "" {
		orgName = "Organization"
	}
	orgSlug = strings.TrimSpace(opt.OrgSlug)
	if orgSlug == "" {
		orgSlug = core.Slugify(orgName)
	}
	if orgSlug == "" {
		return "", "", "", "", fmt.Errorf("bootstrap org slug is required")
	}
	wsName = strings.TrimSpace(opt.Workspace)
	if wsName == "" {
		wsName = "Main"
	}
	wsSlug = strings.TrimSpace(opt.WsSlug)
	if wsSlug == "" {
		wsSlug = core.Slugify(wsName)
	}
	return orgName, orgSlug, wsName, wsSlug, nil
}

func validateBootstrap(email, password, wsName, wsSlug string) error {
	email = strings.TrimSpace(strings.ToLower(email))
	if !strings.Contains(email, "@") || len(email) > 254 {
		return fmt.Errorf("FLUTICS_BOOTSTRAP_ADMIN_EMAIL must be a valid email address")
	}
	if len(strings.TrimSpace(password)) < 8 {
		return fmt.Errorf("FLUTICS_BOOTSTRAP_ADMIN_PASSWORD must be at least 8 characters")
	}
	if strings.TrimSpace(wsName) == "" || !core.ValidWorkspaceSlug(wsSlug) {
		return fmt.Errorf("FLUTICS_BOOTSTRAP_WORKSPACE must produce a valid workspace slug (got %q)", wsSlug)
	}
	return nil
}

// ensureOrg names the default org. Single-tenant requests resolve to it (org.DefaultID), so the
// bootstrap admin must live there or password login cannot see the user under RLS.
func ensureOrg(ctx context.Context, tx pgx.Tx, name string) (string, error) {
	id := org.DefaultID.String()
	tag, err := tx.Exec(ctx, `update flutics.orgs set name = $2 where id = $1`, id, name)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", fmt.Errorf("default org %s is missing", id)
	}
	return id, nil
}

func ensureBootstrapUser(ctx context.Context, tx pgx.Tx, orgID, email, pwdHash string) (string, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	var id string
	err := tx.QueryRow(ctx, `select id from flutics.users where lower(email) = lower($1)`, email).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errorsIsNoRows(err) {
		return "", err
	}
	name := strings.Split(email, "@")[0]
	err = tx.QueryRow(ctx, `insert into flutics.users(org_id, email, name, password_hash, source, is_instance_admin)
		values ($1,$2,$3,$4,'local',true) returning id`, orgID, email, name, pwdHash).Scan(&id)
	return id, err
}

func ensureWorkspace(ctx context.Context, tx pgx.Tx, orgID, name, slug, creatorID string) (string, error) {
	if _, err := tx.Exec(ctx, `insert into flutics.workspaces(org_id, slug, name, created_by) values ($1,$2,$3,$4) on conflict (org_id, slug) do nothing`,
		orgID, slug, name, creatorID); err != nil {
		return "", err
	}
	var id string
	if err := tx.QueryRow(ctx, `select id from flutics.workspaces where org_id = $1 and slug = $2`, orgID, slug).Scan(&id); err != nil {
		return "", err
	}
	return id, nil
}

func ensureMember(ctx context.Context, tx pgx.Tx, orgID, wsID, userID string) error {
	_, err := tx.Exec(ctx, `insert into flutics.workspace_members(workspace_id, user_id, source, org_id) values ($1,$2,'local',$3) on conflict do nothing`, wsID, userID, orgID)
	return err
}

func bindRole(ctx context.Context, s *core.Service, tx pgx.Tx, orgID, wsID, roleID, userID string) error {
	if !s.Cfg.WriteAccessGrantsOnly() {
		if _, err := tx.Exec(ctx, `insert into flutics.role_bindings(workspace_id, role_id, subject_type, subject_id, org_id) values ($1,$2,'user',$3,$4) on conflict do nothing`,
			wsID, roleID, userID, orgID); err != nil {
			return err
		}
	}
	if s.Cfg.DualWriteAccessGrants() {
		return s.MirrorWorkspaceRoleBinding(ctx, tx, wsID, "user", userID, roleID)
	}
	return nil
}

func errorsIsNoRows(err error) bool {
	return errors.Is(err, pgx.ErrNoRows)
}
