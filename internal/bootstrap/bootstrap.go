// Package bootstrap creates the first org, workspace and Owner user on an empty database.
package bootstrap

import (
	"context"
	"fmt"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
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

// Run creates org, workspace and Owner when meadow.users is empty. It is a no-op
// when any user already exists or when email/password are missing.
func Run(ctx context.Context, s *core.Service, opt Options) error {
	email := strings.TrimSpace(opt.Email)
	password := strings.TrimSpace(opt.Password)
	if email == "" || password == "" {
		return nil
	}
	var hasUsers bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from meadow.users)`).Scan(&hasUsers); err != nil {
		return err
	}
	if hasUsers {
		return nil
	}
	if err := rbac.EnsureBuiltins(ctx, s.DB); err != nil {
		return err
	}
	orgName := strings.TrimSpace(opt.OrgName)
	if orgName == "" {
		orgName = "Organization"
	}
	orgSlug := strings.TrimSpace(opt.OrgSlug)
	if orgSlug == "" {
		orgSlug = core.Slugify(orgName)
	}
	if orgSlug == "" {
		return fmt.Errorf("bootstrap org slug is required")
	}
	var orgID string
	if err := s.DB.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ($1,$2) returning id`, orgSlug, orgName).Scan(&orgID); err != nil {
		return fmt.Errorf("bootstrap org: %w", err)
	}
	u, err := s.CreateUser(ctx, orgID, email, email, password, "local", nil)
	if err != nil {
		return fmt.Errorf("bootstrap user: %w", err)
	}
	wsName := strings.TrimSpace(opt.Workspace)
	if wsName == "" {
		wsName = "Main"
	}
	wsSlug := strings.TrimSpace(opt.WsSlug)
	if wsSlug == "" {
		wsSlug = core.Slugify(wsName)
	}
	if _, err := s.CreateWorkspace(ctx, orgID, wsName, wsSlug, u.ID); err != nil {
		return fmt.Errorf("bootstrap workspace: %w", err)
	}
	return nil
}
