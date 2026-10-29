package server

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

const snowApp = `
manifest: 1
name: Warehouse Report
slug: warehouse-report
toolchain: "2026.10"
connections:
  - name: %CONN%
    kind: snowflake
queries:
  - id: revenue
    connection: %CONN%
    role: FINANCE_ANALYST
    %WH%
    rate_limit: 30/min
    sql: |
      select region, sum(amount) as amount from analytics.finance.bookings
      where booked_at >= :since group by region
    args:
      since: { type: date }
`

func snowManifest(conn, wh string) []byte {
	return []byte(strings.NewReplacer("%CONN%", conn, "%WH%", wh).Replace(snowApp))
}

func TestConnectionsOverHTTP(t *testing.T) {
	e := setup(t)
	owner, admin, builder, member := e.login("owner"), e.login("admin"), e.login("builder"), e.login("member")
	adminBase := "/api/v1/admin/connections"
	wsBase := "/api/v1/workspaces/ws-a/connections"
	body := map[string]any{"name": "warehouse", "account": "acme-analytics", "oauth_client_id": "client-123",
		"oauth_client_secret": "super-secret-value", "default_role": "ANALYST", "default_warehouse": "REPORTING_WH", "warehouses": []string{"REPORTING_WH", "ADHOC_WH"},
		"availability": "selected", "workspace_ids": []string{e.wsA.ID}, "allowed_roles": []string{}}

	for name, c := range map[string]*client{"builder": builder, "member": member} {
		if st := c.do("POST", adminBase, body, nil); st != 403 {
			t.Fatalf("%s creating admin connection: want 403, got %d", name, st)
		}
	}
	var created core.AdminConnectionInfo
	resp := owner.req("POST", adminBase, jsonBody(body), "application/json")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("owner create: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "super-secret-value") {
		t.Fatal("secret echoed by the API")
	}
	mustJSON(t, raw, &created)
	if !created.HasSecret || created.Kind != "snowflake" {
		t.Fatalf("created: %+v", created)
	}
	enable := map[string]any{"connection_id": created.ID, "alias": "warehouse"}
	if st := admin.do("POST", wsBase+"/enable", enable, nil); st != 200 {
		t.Fatalf("enable: %d", st)
	}
	if st := owner.do("POST", adminBase, body, nil); st != 409 {
		t.Fatalf("duplicate global name: want 409, got %d", st)
	}
	var list []core.ConnectionInfo
	if st := member.do("GET", wsBase, nil, &list); st != 200 || len(list) != 1 || list[0].Name != "warehouse" {
		t.Fatalf("member list: %d %+v", st, list)
	}
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	pub := func(y []byte) error {
		_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: y, Bundle: []byte("export default function A(){return null}"),
			ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
		return err
	}
	if err := pub(snowManifest("lakehouse", "")); err == nil || !strings.Contains(err.Error(), "connection lakehouse is not registered") {
		t.Fatalf("unknown connection: %v", err)
	}
	if err := pub(snowManifest("warehouse", "warehouse: OTHER_WH")); err == nil || !strings.Contains(err.Error(), "warehouse OTHER_WH is not allowed") {
		t.Fatalf("warehouse allowlist: %v", err)
	}
	if err := pub(snowManifest("warehouse", "")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	q := "/api/v1/workspaces/ws-a/apps/warehouse-report/queries/revenue"
	var res map[string]any
	if st := owner.do("POST", q, map[string]any{"args": map[string]any{"since": "2026-01-01"}}, &res); st != 401 {
		t.Fatalf("snowflake query: want 401 auth, got %d %q", st, ErrorMessageFromJSON(res))
	}
	if st := admin.do("GET", wsBase, nil, &list); st != 200 || len(list[0].UsedBy) != 1 {
		t.Fatalf("used_by: %+v", list)
	}
	if st := admin.do("PUT", adminBase+"/"+created.ID, body, nil); st != 403 {
		t.Fatalf("workspace admin PUT admin connection: want 403, got %d", st)
	}
	if st := admin.do("DELETE", wsBase+"/"+created.ID, nil, &res); st != 409 {
		t.Fatalf("disable in use: %d", st)
	}
	must(t, e.svc.DeleteApp(ctx, appID(t, e, "warehouse-report")))
	if st := admin.do("DELETE", wsBase+"/"+created.ID, nil, nil); st != 200 {
		t.Fatalf("disable: %d", st)
	}
}

func appID(t *testing.T, e *env, slug string) string {
	a, err := e.svc.FindApp(ctx, slug)
	must(t, err)
	return a.ID
}

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

func mustJSON(t *testing.T, b []byte, v any) {
	t.Helper()
	must(t, json.Unmarshal(b, v))
}
