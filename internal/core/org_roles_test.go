package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgRoleCatalogAndWorkspaceBind(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_roles")
	cfg.Cell.Mode = true
	svc := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	orgID, err := svc.DefaultOrgID(ctx)
	must(t, err)
	u, err := svc.CreateUser(ctx, orgID, "org-role@t.test", "or", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, orgID, "Roles", "roles-ws", u.ID)
	must(t, err)

	role, err := svc.CreateOrgRole(ctx, "CatalogRole", "", []string{rbac.AppsRead})
	if err != nil {
		t.Fatal(err)
	}
	roles, err := svc.ListRoles(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range roles {
		if r.ID == role.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("workspace ListRoles should include org custom role")
	}
	if _, err := svc.roleInWorkspace(ctx, ws.ID, role.ID); err != nil {
		t.Fatalf("roleInWorkspace: %v", err)
	}
}
