package server

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func mpManifestWithGroups(groupsYAML string) []byte {
	return []byte(fmt.Sprintf(`manifest: 1
name: Shop
slug: mp-shop
version: 1.0.0
toolchain: "2026.10"
%s
tables:
  items:
    columns:
      name: { type: text }
`, groupsYAML))
}

// marketplaceInstaller is an org user who can open marketplace install but lacks groups:create.
func marketplaceInstaller(t *testing.T, e *env) *client {
	t.Helper()
	u, err := e.svc.CreateUser(ctx, e.org, "mp-installer@t.test", "mp-installer", pw, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	roleID, err := e.svc.CreateRole(ctx, e.wsA.ID, "MP Installer", "", []string{
		rbac.WorkspacesUpdate, rbac.AppsCreate, rbac.AppsUpdate, rbac.GroupsRead,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.wsA.ID, u.ID, "local"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", u.ID, []string{roleID}); err != nil {
		t.Fatal(err)
	}
	return e.login("mp-installer@t.test")
}

func orgGroupBySlug(t *testing.T, e *env, slug string) *core.OrgGroup {
	t.Helper()
	gs, err := e.svc.ListOrgGroups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.Slug == slug {
			return g
		}
	}
	return nil
}

func TestMarketplaceInstallCreatesDeclaredGroup(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Finance Approvers
    description: Approve invoices
`)
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, &res); st != 200 && st != 201 {
		t.Fatalf("install: %d %+v", st, res)
	}
	created, _ := res["groups_created"].([]any)
	if len(created) != 1 || created[0] != "Finance Approvers" {
		t.Fatalf("groups_created %+v", res["groups_created"])
	}
	g := orgGroupBySlug(t, e, "finance-approvers")
	if g == nil || g.Description != "Approve invoices" || g.Source != "local" {
		t.Fatalf("group %+v", g)
	}
	var n int
	if err := e.svc.DB.QueryRow(context.Background(), `select count(*) from flutics.role_bindings rb
		join flutics.org_groups og on og.id = rb.subject_id and rb.subject_type = 'group'
		where og.slug = $1`, g.Slug).Scan(&n); err != nil || n != 0 {
		t.Fatalf("role bindings for new group: %d err=%v", n, err)
	}
}

func TestMarketplaceInstallReusesExistingGroup(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Finance Approvers
    description: Manifest text
`)
	admin := e.login("admin")
	var g0 map[string]any
	if st := admin.do("POST", "/api/v1/org/groups", map[string]any{
		"name": "Finance Approvers", "description": "Kept desc", "members": []string{e.users["member"].ID},
	}, &g0); st != 201 {
		t.Fatalf("create group: %d", st)
	}
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, &res); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
	if res["groups_created"] != nil {
		t.Fatalf("groups_created should be omitted: %+v", res["groups_created"])
	}
	g := orgGroupBySlug(t, e, "finance-approvers")
	if g == nil || g.Description != "Kept desc" || len(g.Members) != 1 || g.Members[0].ID != e.users["member"].ID {
		t.Fatalf("group unchanged: %+v", g)
	}
}

func TestMarketplaceInstallMissingGroupForbidden(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Invoice Approvers
`)
	installer := marketplaceInstaller(t, e)
	var errBody map[string]any
	if st := installer.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, &errBody); st != 403 {
		t.Fatalf("install: %d %+v", st, errBody)
	}
	errObj, _ := errBody["error"].(map[string]any)
	msg, _ := errObj["message"].(string)
	if !strings.Contains(msg, "groups:create") || !strings.Contains(msg, "Invoice Approvers") {
		t.Fatalf("error %q", msg)
	}
	ver, have, err := e.server.workspaceAppVersion(context.Background(), e.wsA.ID, "mp-shop")
	if err != nil || have || ver != "" {
		t.Fatalf("app installed: have=%v ver=%q err=%v", have, ver, err)
	}
}

func TestMarketplaceInstallMissingGroupOkWhenExists(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Invoice Approvers
`)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/groups", map[string]any{"name": "Invoice Approvers"}, nil); st != 201 {
		t.Fatalf("precreate: %d", st)
	}
	installer := marketplaceInstaller(t, e)
	if st := installer.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
}

func TestMarketplaceBundleGroupPrecheckBeforeInstall(t *testing.T) {
	e := bundleFakeEnv(t, false)
	origA := append([]byte(nil), mpMemberAManifest...)
	t.Cleanup(func() { mpMemberAManifest = origA })
	mpMemberAManifest = []byte(`manifest: 1
name: A
slug: mp-a
version: 1.0.0
toolchain: "2026.10"
groups:
  - name: Bundle Group
tables:
  items:
    columns:
      name: { type: text }
`)
	installer := marketplaceInstaller(t, e)
	var errBody map[string]any
	if st := installer.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, &errBody); st != 403 {
		t.Fatalf("install: %d %+v", st, errBody)
	}
	_, haveA, _ := e.server.workspaceAppVersion(context.Background(), e.wsA.ID, "mp-a")
	_, haveB, _ := e.server.workspaceAppVersion(context.Background(), e.wsA.ID, "mp-b")
	if haveA || haveB {
		t.Fatal("bundle apps installed before group check")
	}
}

func TestMarketplaceUninstallLeavesDeclaredGroup(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Stays After Uninstall
`)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
	if st := admin.do("DELETE", "/api/v1/w/ws-a/apps/mp-shop", nil, nil); st != 204 && st != 200 {
		t.Fatalf("uninstall: %d", st)
	}
	if orgGroupBySlug(t, e, "stays-after-uninstall") == nil {
		t.Fatal("group removed on uninstall")
	}
}

func TestMarketplaceListingGroupsPreview(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: Finance Approvers
    description: Approve invoices
`)
	admin := e.login("admin")
	var out map[string]any
	if st := admin.do("GET", "/api/v1/org/marketplace/listings/pub/mp-shop/groups", nil, &out); st != 200 {
		t.Fatalf("groups preview: %d", st)
	}
	rows, _ := out["groups"].([]any)
	if len(rows) != 1 {
		t.Fatalf("groups %+v", out)
	}
	row, _ := rows[0].(map[string]any)
	if row["exists"] != false || row["name"] != "Finance Approvers" {
		t.Fatalf("row %+v", row)
	}
	if st := admin.do("POST", "/api/v1/org/groups", map[string]any{"name": "Finance Approvers"}, nil); st != 201 {
		t.Fatalf("create: %d", st)
	}
	if st := admin.do("GET", "/api/v1/org/marketplace/listings/pub/mp-shop/groups", nil, &out); st != 200 {
		t.Fatalf("preview again: %d", st)
	}
	rows, _ = out["groups"].([]any)
	row, _ = rows[0].(map[string]any)
	if row["exists"] != true {
		t.Fatalf("exists %+v", row)
	}
}

func TestMarketplaceGroupExistsByOrgGroupNameCaseInsensitive(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	if _, err := e.svc.UpsertOrgGroupFromDirectory(context.Background(), "Sales Team", "ext-12345", "scim", "ext-12345", false); err != nil {
		t.Fatal(err)
	}
	f.manifestYAML = mpManifestWithGroups(`groups:
  - name: sales team
    description: Same name different slug
`)
	admin := e.login("admin")
	var out map[string]any
	if st := admin.do("GET", "/api/v1/org/marketplace/listings/pub/mp-shop/groups", nil, &out); st != 200 {
		t.Fatalf("preview: %d", st)
	}
	rows, _ := out["groups"].([]any)
	row, _ := rows[0].(map[string]any)
	if row["exists"] != true {
		t.Fatalf("preview exists: %+v", row)
	}
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, &res); st != 200 && st != 201 {
		t.Fatalf("install: %d %+v", st, res)
	}
	if res["groups_created"] != nil {
		t.Fatalf("groups_created should be omitted: %+v", res["groups_created"])
	}
}

func TestMarketplaceInvalidDeclaredGroupsCreateNothing(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	f.manifestYAML = mpManifestWithGroups("groups:\n  - name: Admin\n  - name: Finance Approvers\n")
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, &res); st != 422 {
		t.Fatalf("want 422, got %d %+v", st, res)
	}
	if g := orgGroupBySlug(t, e, "finance-approvers"); g != nil {
		t.Fatalf("group created from a rejected manifest: %+v", g)
	}
}
