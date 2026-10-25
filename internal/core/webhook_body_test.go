package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCallWebhookSettingsAllowlistAndBody(t *testing.T) {
	f := setup(t)
	f.s.Cfg.WebhookAllow = nil
	f.s.Cfg.EgressAllow = nil
	f.s.Cfg.WebhookMaxBody = 64

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/oficial/ele2026/544/a b.json":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"pst":12.5}`)
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(strings.Repeat("x", 200)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	manifest := `
manifest: 1
name: Hooks
slug: hooks-body
actions:
  - id: tse_fetch
    kind: call_webhook
    request:
      method: GET
      url: "` + srv.URL + `/oficial/{{args.path}}"
    args:
      path: text
    rate_limit: 100/min
  - id: big
    kind: call_webhook
    limits: { timeout: 2s }
    request:
      method: GET
      url: "` + srv.URL + `/big"
    rate_limit: 100/min
`
	_, err := f.publish(t, f.wsA, f.owner, manifest)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, f.wsA.ID, "hooks-body")
	must(t, err)
	id := f.ident(t, f.alice, f.wsA)

	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("empty allowlist: %v", err)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsB.ID, f.owner.ID, []string{"127.0.0.1"}))
	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("other workspace allowlist applied: %v", err)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"127.0.0.1"}))
	res, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil)
	must(t, err)
	if gotPath != "/oficial/ele2026/544/a b.json" {
		t.Fatalf("path %q", gotPath)
	}
	if res.Status != 200 || len(res.Rows) != 1 {
		t.Fatalf("result %+v", res)
	}
	row := res.Rows[0]
	body, ok := row["body"].(map[string]any)
	if !ok || body["pst"] != json.Number("12.5") {
		t.Fatalf("body %#v", row["body"])
	}
	if row["content_type"] != "application/json" || row["status"] != 200 {
		t.Fatalf("row %#v", row)
	}

	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "../secret"}, id, nil); status(err) != 400 {
		t.Fatalf("dotdot: %v", err)
	}
	if _, err := f.s.RunAction(ctx, app.ID, "big", nil, id, nil); status(err) != 502 {
		t.Fatalf("size cap: %v", err)
	}

	must(t, f.s.ReplaceAllowlist(ctx, "egress", "org", f.org, "", f.owner.ID, []string{"example.com"}))
	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("egress should constrain: %v", err)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "egress", "org", f.org, "", f.owner.ID, []string{}))

	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.audit_events where action = 'allowlist.update' and workspace_id = $1`, f.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatal("expected workspace audit row")
	}
	var details string
	must(t, f.s.DB.QueryRow(ctx, `select details::text from meadow.audit_events where action = 'allowlist.update' and workspace_id is null order by id desc limit 1`).Scan(&details))
	if !strings.Contains(details, `"scope": "org"`) || !strings.Contains(details, "example.com") {
		t.Fatalf("org audit %s", details)
	}
	if err := f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"*.com"}); err == nil {
		t.Fatal("accepted *.com")
	}
}
