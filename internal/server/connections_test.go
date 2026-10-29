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
	base := "/api/v1/workspaces/ws-a/connections"
	body := map[string]any{"name": "warehouse", "account": "acme-analytics", "oauth_client_id": "client-123",
		"oauth_client_secret": "super-secret-value", "default_role": "ANALYST", "warehouses": []string{"REPORTING_WH", "ADHOC_WH"}}

	for name, c := range map[string]*client{"builder": builder, "member": member} {
		if st := c.do("POST", base, body, nil); st != 403 {
			t.Fatalf("%s creating a connection: want 403, got %d", name, st)
		}
	}
	if st := e.login("outsider").do("GET", base, nil, nil); st != 404 && st != 403 {
		t.Fatalf("outsider listing connections: %d", st)
	}
	var created core.ConnectionInfo
	resp := admin.req("POST", base, jsonBody(body), "application/json")
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("admin create: %d %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "super-secret-value") {
		t.Fatal("secret echoed by the API")
	}
	mustJSON(t, raw, &created)
	if !created.HasSecret || created.Kind != "snowflake" || len(created.Warehouses) != 2 {
		t.Fatalf("created: %+v", created)
	}
	var enc []byte
	must(t, e.svc.DB.QueryRow(ctx, `select oauth_client_secret_enc from meadow.connections where id = $1`, created.ID).Scan(&enc))
	if len(enc) == 0 || strings.Contains(string(enc), "super-secret-value") {
		t.Fatal("secret not sealed at rest")
	}
	if st := admin.do("POST", base, body, nil); st != 409 {
		t.Fatalf("duplicate name: want 409, got %d", st)
	}
	bad := map[string]any{"name": "Bad Name", "account": "acme", "oauth_client_id": "x"}
	if st := admin.do("POST", base, bad, nil); st != 400 {
		t.Fatalf("invalid name: want 400, got %d", st)
	}
	// Members see id and name only.
	var list []core.ConnectionInfo
	if st := member.do("GET", base, nil, &list); st != 200 || len(list) != 1 || list[0].Name != "warehouse" || list[0].Account != "" || list[0].OAuthClientID != "" {
		t.Fatalf("member list: %d %+v", st, list)
	}
	if st := admin.do("GET", base, nil, &list); st != 200 || list[0].OAuthClientID != "client-123" {
		t.Fatalf("admin list: %d %+v", st, list)
	}
	// Blank secret keeps the stored one; renames are refused.
	upd := map[string]any{"account": "acme-analytics", "oauth_client_id": "client-456", "default_warehouse": "REPORTING_WH", "warehouses": []string{"REPORTING_WH", "ADHOC_WH"}}
	var updated core.ConnectionInfo
	if st := admin.do("PUT", base+"/"+created.ID, upd, &updated); st != 200 || !updated.HasSecret || updated.OAuthClientID != "client-456" || updated.DefaultRole != "" {
		t.Fatalf("update: %d %+v", st, updated)
	}
	upd["name"] = "renamed"
	if st := admin.do("PUT", base+"/"+created.ID, upd, nil); st != 400 {
		t.Fatalf("rename: want 400, got %d", st)
	}
	if st := member.do("PUT", base+"/"+created.ID, upd, nil); st != 403 {
		t.Fatalf("member update: want 403, got %d", st)
	}
	if st := member.do("DELETE", base+"/"+created.ID, nil, nil); st != 403 {
		t.Fatalf("member delete: want 403, got %d", st)
	}

	// Publishing checks the registry.
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	pub := func(y []byte) error {
		_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: y, Bundle: []byte("export default function A(){return null}"),
			ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
		return err
	}
	if err := pub(snowManifest("lakehouse", "")); err == nil || !strings.Contains(err.Error(), "connection lakehouse is not registered in this workspace") {
		t.Fatalf("unknown connection: %v", err)
	}
	if err := pub(snowManifest("warehouse", "warehouse: OTHER_WH")); err == nil || !strings.Contains(err.Error(), "warehouse OTHER_WH is not allowed") {
		t.Fatalf("warehouse allowlist: %v", err)
	}
	if err := pub(snowManifest("warehouse", "")); err != nil { // default warehouse applies
		t.Fatalf("publish: %v", err)
	}

	// Running a Snowflake query: argument checks first, then auth required (OAuth).
	q := "/api/v1/workspaces/ws-a/apps/warehouse-report/queries/revenue"
	var res map[string]any
	if st := owner.do("POST", q, map[string]any{"args": map[string]any{"since": "not a date"}}, &res); st != 400 {
		t.Fatalf("bad arg: want 400, got %d %s", st, ErrorMessageFromJSON(res))
	}
	if st := owner.do("POST", q, map[string]any{"args": map[string]any{"since": "2026-01-01"}}, &res); st != 401 || !strings.Contains(ErrorMessageFromJSON(res), "connect Snowflake") {
		t.Fatalf("snowflake query: want 401 auth, got %d %q", st, ErrorMessageFromJSON(res))
	}

	// In use: cannot be deleted; listed with its app.
	if st := admin.do("GET", base, nil, &list); st != 200 || len(list[0].UsedBy) != 1 || list[0].UsedBy[0].Slug != "warehouse-report" {
		t.Fatalf("used_by: %+v", list)
	}
	if st := admin.do("DELETE", base+"/"+created.ID, nil, &res); st != 409 || !strings.Contains(ErrorMessageFromJSON(res), "Warehouse Report") {
		t.Fatalf("delete in use: %d %q", st, ErrorMessageFromJSON(res))
	}
	must(t, e.svc.DeleteApp(ctx, appID(t, e, "warehouse-report")))
	if st := admin.do("DELETE", base+"/"+created.ID, nil, nil); st != 200 {
		t.Fatalf("delete: %d", st)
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
