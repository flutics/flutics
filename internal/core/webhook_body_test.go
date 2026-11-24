package core

import (
	"encoding/json"
	"io"
	"net"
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
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("hooks-body"))
	must(t, err)
	id := f.ident(t, f.alice, f.wsA)

	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("empty allowlist: %v", err)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsB.ID, f.owner.ID, []string{"example.com"}))
	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("other workspace allowlist applied: %v", err)
	}
	if err := f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"127.0.0.1"}); err == nil {
		t.Fatal("workspace listed a loopback address")
	}
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "instance", "", "", f.owner.ID, []string{"127.0.0.1"}))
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
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"resultados.tse.jus.br"}))

	if err := f.s.ReplaceAllowlist(ctx, "egress", "org", f.org, "", f.owner.ID, []string{"example.com"}); err == nil {
		t.Fatal("org egress accepted")
	}
	must(t, f.s.ReplaceAllowlist(ctx, "egress", "instance", "", "", f.owner.ID, []string{"example.com"}))
	if _, err := f.s.RunAction(ctx, app.ID, "tse_fetch", map[string]any{"path": "ele2026/544/a b.json"}, id, nil); status(err) != 403 {
		t.Fatalf("egress should constrain: %v", err)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "egress", "instance", "", "", f.owner.ID, []string{}))

	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'allowlist.update' and workspace_id = $1`, f.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatal("expected workspace audit row")
	}
	var details string
	must(t, f.s.DB.QueryRow(ctx, `select details::text from flutics.audit_events where action = 'allowlist.update' and workspace_id is null order by id desc limit 1`).Scan(&details))
	if !strings.Contains(details, `"scope": "instance"`) || !strings.Contains(details, "example.com") {
		t.Fatalf("instance egress audit %s", details)
	}
	if err := f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"*.com"}); err == nil {
		t.Fatal("accepted *.com")
	}
}

func TestAllowlistPrivilegedScope(t *testing.T) {
	f := setup(t)
	f.s.Cfg.WebhookAllow = nil
	f.s.Cfg.EgressAllow = nil

	for _, raw := range []string{"127.0.0.1", "10.1.2.3", "localhost", "http://169.254.169.254/latest", "[::1]"} {
		if err := f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{raw}); err == nil {
			t.Fatalf("workspace accepted %q", raw)
		}
		if err := f.s.ReplaceAllowlist(ctx, "webhook", "org", f.org, "", f.owner.ID, []string{raw}); err == nil {
			t.Fatalf("org accepted %q", raw)
		}
	}
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "instance", "", "", f.owner.ID, []string{"localhost"}))
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "instance", "", "", f.owner.ID, []string{"127.0.0.1"}))
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "workspace", "", f.wsA.ID, f.owner.ID, []string{"resultados.tse.jus.br"}))
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "org", f.org, "", f.owner.ID, []string{"*.example.com"}))

	if err := f.s.ReplaceAllowlist(ctx, "egress", "workspace", "", f.wsA.ID, f.owner.ID, []string{"example.com"}); err == nil {
		t.Fatal("workspace egress accepted")
	}
	if err := f.s.ReplaceAllowlist(ctx, "egress", "org", f.org, "", f.owner.ID, []string{"example.com"}); err == nil {
		t.Fatal("org egress accepted")
	}
	_, err := f.s.DB.Exec(ctx, `insert into flutics.allowlist_entries(kind, scope, workspace_id, pattern)
		values ('webhook', 'workspace', $1, '10.1.2.3')`, f.wsA.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.allowlist_entries(kind, scope, org_id, pattern)
		values ('webhook', 'org', $1, 'localhost')`, f.org)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.allowlist_entries(kind, scope, org_id, pattern)
		values ('egress', 'org', $1, 'evil.example')`, f.org)
	must(t, err)

	pats, err := f.s.dialPermitPatterns(ctx)
	must(t, err)
	for _, p := range pats {
		if p == "10.1.2.3" || p == "localhost" {
			t.Fatalf("dial permit included unprivileged entry %q in %v", p, pats)
		}
	}
	if _, err := chooseDialIP([]net.IP{net.ParseIP("10.1.2.3")}, pats); err == nil {
		t.Fatal("workspace private IP exempted dial")
	}
	if _, err := chooseDialIP([]net.IP{net.ParseIP("127.0.0.1")}, pats); err != nil {
		t.Fatalf("instance loopback: %v", err)
	}

	eg, err := f.s.effectiveAllowPatterns(ctx, f.wsA.ID, "egress")
	must(t, err)
	if len(eg) != 0 {
		t.Fatalf("org egress still applied: %v", eg)
	}
	must(t, f.s.ReplaceAllowlist(ctx, "egress", "instance", "", "", f.owner.ID, []string{"example.com"}))
	eg, err = f.s.effectiveAllowPatterns(ctx, f.wsA.ID, "egress")
	must(t, err)
	if len(eg) != 1 || eg[0] != "example.com" {
		t.Fatalf("instance egress: %v", eg)
	}
	page, err := f.s.AllowlistPage(ctx, f.wsA.ID)
	must(t, err)
	if len(page.Egress.Org) != 0 || len(page.Egress.Workspace) != 0 || len(page.Egress.Instance) != 1 {
		t.Fatalf("egress page %+v", page.Egress)
	}
}
