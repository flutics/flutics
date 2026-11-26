// Package seed creates the local development data set: the Acme organization,
// workspaces, users, and groups.
package seed

import (
	"context"
	"fmt"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

// AdminEmail is the seeded development administrator.
const AdminEmail = "admin@acme.test"

type person struct{ key, email, name string }

var people = []person{
	{"admin", AdminEmail, "Robin Hayes"},
	{"sam", "sam@acme.test", "Sam Rivera"},
	{"taylor", "taylor@acme.test", "Taylor Morgan"},
	{"alex", "alex@acme.test", "Alex Kim"},
	{"jordan", "jordan@acme.test", "Jordan Lee"},
	{"casey", "casey@acme.test", "Casey Patel"},
	{"riley", "riley@acme.test", "Riley Chen"},
}

// Run seeds the database if the Acme org does not exist yet.
func Run(ctx context.Context, s *core.Service, password string) error {
	var exists bool
	if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.users where lower(email) = lower($1))`, AdminEmail).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	// ponytail: self-host seed runs only when FLUTICS_CELL_MODE is off; use the default
	// org so the pool GUC (DefaultID) matches row org_id under FORCE RLS.
	orgID := org.DefaultID.String()
	ctx = org.WithContext(ctx, org.DefaultID)
	if _, err := s.DB.Exec(ctx, `update flutics.orgs set name = 'Acme' where id = $1`, orgID); err != nil {
		return err
	}
	if err := rbac.EnsureBuiltins(ctx, s.DB); err != nil {
		return err
	}
	ids := map[string]string{}
	for _, p := range people {
		u, err := s.CreateUser(ctx, orgID, p.email, p.name, password, "local", nil)
		if err != nil {
			return fmt.Errorf("seed user %s: %w", p.email, err)
		}
		ids[p.key] = u.ID
	}
	s.DB.Exec(ctx, `update flutics.users set source = 'scim', external_id = 'entra-' || left(id::text, 8) where email in ('sam@acme.test','taylor@acme.test','alex@acme.test','jordan@acme.test','casey@acme.test')`)

	sales, err := s.CreateWorkspace(ctx, orgID, "Acme Sales", "acme-sales", ids["admin"])
	if err != nil {
		return err
	}
	finance, err := s.CreateWorkspace(ctx, orgID, "Acme Finance", "acme-finance", ids["admin"])
	if err != nil {
		return err
	}
	ops, err := s.CreateWorkspace(ctx, orgID, "Acme Ops", "acme-ops", ids["admin"])
	if err != nil {
		return err
	}
	type grp struct {
		name, role, source string
		members            []string
	}
	salesGroups := []grp{
		{"Platform Admins", "Owner", "local", []string{"admin"}},
		{"IT", "Admin", "scim", []string{"alex"}},
		{"Sales Ops", "Builder", "scim", []string{"sam", "admin"}},
		{"Finance Analytics", "Builder", "scim", []string{"jordan", "admin"}},
		{"Sales", "Member", "scim", []string{"taylor", "sam"}},
		{"Operations", "Member", "scim", []string{"casey"}},
		{"Contractors", "Viewer", "local", []string{"riley"}},
	}
	mk := func(wsID string, groups []grp) error {
		for _, g := range groups {
			var ext *string
			if g.source == "scim" {
				e := "entra-" + core.Slugify(g.name)
				ext = &e
			}
			gr, err := s.CreateGroup(ctx, wsID, g.name, "", g.source, ext)
			if err != nil {
				return err
			}
			mem := []string{}
			for _, m := range g.members {
				mem = append(mem, ids[m])
			}
			if err := s.SetGroupMembers(ctx, wsID, gr.ID, mem); err != nil {
				return err
			}
			if err := s.SetSubjectRoles(ctx, wsID, "group", gr.ID, []string{s.BuiltinRoleID(ctx, g.role)}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := mk(sales.ID, salesGroups); err != nil {
		return err
	}
	if err := mk(finance.ID, []grp{{"Platform Admins", "Owner", "local", []string{"admin"}}, {"Finance Analytics", "Builder", "scim", []string{"jordan"}}, {"Finance", "Member", "scim", []string{"taylor"}}}); err != nil {
		return err
	}
	if err := mk(ops.ID, []grp{{"Platform Admins", "Owner", "local", []string{"admin"}}, {"Operations", "Member", "scim", []string{"casey", "alex"}}}); err != nil {
		return err
	}

	if err := s.PutPrefs(ctx, ids["admin"], "light", &sales.ID); err != nil {
		return err
	}
	if err := s.PutTabs(ctx, ids["admin"], sales.ID, []string{"home", "catalog"}); err != nil {
		return err
	}
	if err := s.PutSidebar(ctx, ids["admin"], sales.ID, []core.SidebarItem{
		{Type: "page", Ref: "home"}, {Type: "page", Ref: "catalog"},
	}); err != nil {
		return err
	}
	return nil
}
