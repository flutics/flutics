package server

import (
	"testing"

	"github.com/flutics/flutics/internal/core"
)

func TestWorkspaceAdminCannotOverwriteInstanceWorkspaceQuota(t *testing.T) {
	e := setup(t)
	if err := e.svc.SetQuota(ctx, "workspace", e.wsA.ID, core.QuotaQueriesPerMinute, 25); err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin")
	body := map[string]any{"scope": "workspace", "metric": core.QuotaQueriesPerMinute, "limit": 5}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/quotas", body, nil); st != 200 {
		t.Fatalf("local cap: want 200 got %d", st)
	}
	var inst int64
	must(t, e.svc.DB.QueryRow(ctx, `select limit_value from flutics.quotas where scope = 'workspace' and scope_id = $1 and metric = $2`,
		e.wsA.ID, core.QuotaQueriesPerMinute).Scan(&inst))
	if inst != 25 {
		t.Fatalf("instance row overwritten: want 25 got %d", inst)
	}
	body["limit"] = 99
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/quotas", body, nil); st != 400 {
		t.Fatalf("above ceiling: want 400 got %d", st)
	}
}

func TestWorkspaceQuotaListingReturnsOnlyThisWorkspace(t *testing.T) {
	e := setup(t)
	if err := e.svc.SetQuota(ctx, "workspace", e.wsB.ID, core.QuotaQueriesPerMinute, 77); err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin")
	var out struct {
		Quotas []map[string]any `json:"quotas"`
	}
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/quotas", nil, &out); st != 200 {
		t.Fatalf("list: want 200 got %d", st)
	}
	for _, q := range out.Quotas {
		if q["scope"] == "workspace" && q["scope_id"] == e.wsB.ID {
			t.Fatalf("ws-a list included ws-b quota: %#v", q)
		}
	}
}

func TestWorkspaceQuotaRouteCannotSetPlatformScope(t *testing.T) {
	e := setup(t)
	wsAdmin := e.login("outsider") // Owner of ws-b only, not an instance administrator
	if e.svc.IsInstanceAdmin(ctx, e.users["outsider"].ID) {
		t.Fatal("fixture: ws-b owner must not be an instance administrator")
	}
	body := map[string]any{"scope": "platform", "metric": core.QuotaQueriesPerMinute, "limit": 1}
	platformRows := func() (n int) {
		must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.quotas where scope = 'platform'`).Scan(&n))
		return n
	}

	if st := wsAdmin.do("PUT", "/api/v1/workspaces/ws-b/quotas", body, nil); st != 403 {
		t.Errorf("workspace admin, workspace route: want 403, got %d", st)
	}
	if st := wsAdmin.do("PUT", "/api/v1/admin/quotas", body, nil); st != 403 {
		t.Errorf("workspace admin, admin route: want 403, got %d", st)
	}
	body["scope"] = "bogus"
	if st := wsAdmin.do("PUT", "/api/v1/workspaces/ws-b/quotas", body, nil); st != 400 {
		t.Errorf("unknown scope: want 400, got %d", st)
	}
	if n := platformRows(); n != 0 {
		t.Fatalf("denied writes left %d platform quota row(s)", n)
	}

	body["scope"] = "workspace"
	if st := wsAdmin.do("PUT", "/api/v1/workspaces/ws-b/quotas", body, nil); st != 200 {
		t.Errorf("workspace scope: want 200, got %d", st)
	}
	body["scope"] = "platform"
	if st := e.login("owner").do("PUT", "/api/v1/admin/quotas", body, nil); st != 200 {
		t.Errorf("instance admin, admin route: want 200, got %d", st)
	}
	if n := platformRows(); n != 1 {
		t.Fatalf("platform quota rows: want 1, got %d", n)
	}
}
