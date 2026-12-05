package server

import (
	"testing"

	"github.com/flutics/flutics/internal/core"
)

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
