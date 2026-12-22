package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/vault"
)

func latestWebhookCallAudit(t *testing.T, f *fixture) (rowOutcome string, actorName string, details map[string]any, httpStatus *int) {
	t.Helper()
	var raw []byte
	err := f.s.DB.QueryRow(ctx, `select outcome, coalesce(details->>'actor_name',''), details, http_status
		from flutics.audit_events where action = 'app.webhook_call' and workspace_id = $1 order by id desc limit 1`, f.wsA.ID).
		Scan(&rowOutcome, &actorName, &raw, &httpStatus)
	must(t, err)
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return rowOutcome, actorName, details, httpStatus
}

func countWebhookCallAudits(t *testing.T, f *fixture) int {
	t.Helper()
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'app.webhook_call' and workspace_id = $1`, f.wsA.ID).Scan(&n))
	return n
}

func TestWebhookCallAuditHappyPathSigned(t *testing.T) {
	f := setup(t)
	f.s.Cfg.WebhookAllow = nil
	var mu sync.Mutex
	var gotSig, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotSig, gotBody = r.Header.Get(auth.SignatureHeader), string(b)
		mu.Unlock()
		w.WriteHeader(200)
		io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	t.Setenv("FLUTICS_SECRET_HOOK", "whsec_audit")
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "instance", "", "", f.owner.ID, []string{"127.0.0.1"}))
	_, err := f.publish(t, f.wsA, f.owner, `
manifest: 1
name: Hook Audit
slug: hook-audit
actions:
  - id: ping
    kind: call_webhook
    request:
      url: "`+srv.URL+`/ok?q=secret-token"
      sign: hook
      body: { n: 1 }
    rate_limit: 100/min
`)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("hook-audit"))
	must(t, err)
	if _, err := f.s.RunAction(ctx, app.ID, "ping", nil, f.ident(t, f.alice, f.wsA), nil); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if err := auth.VerifyWebhook("whsec_audit", gotSig, []byte(gotBody), 0); err != nil {
		t.Fatalf("signature: %v", err)
	}
	mu.Unlock()

	rowOutcome, _, details, httpSt := latestWebhookCallAudit(t, f)
	if rowOutcome != "ok" || httpSt != nil {
		t.Fatalf("row outcome=%q http=%v", rowOutcome, httpSt)
	}
	if details["outcome"] != "ok" || details["status"] != float64(200) {
		t.Fatalf("meta: %+v", details)
	}
	if details["host"] != "127.0.0.1" || details["signed"] != true {
		t.Fatalf("host/signed: %+v", details)
	}
	raw, _ := json.Marshal(details)
	s := string(raw)
	for _, bad := range []string{srv.URL, "secret-token", "whsec", "q="} {
		if strings.Contains(s, bad) {
			t.Fatalf("audit leaked %q: %s", bad, s)
		}
	}
}

func TestWebhookCallAuditBlockedTarget(t *testing.T) {
	f := setup(t)
	f.s.Cfg.WebhookAllow = nil
	manifest := `
manifest: 1
name: Hook Block
slug: hook-block
actions:
  - id: loopback
    kind: call_webhook
    request:
      method: GET
      url: "http://127.0.0.1/hi"
    rate_limit: 100/min
  - id: meta
    kind: call_webhook
    request:
      method: GET
      url: "http://169.254.169.254/latest"
    rate_limit: 100/min
  - id: private
    kind: call_webhook
    request:
      method: GET
      url: "http://10.0.0.1/internal"
    rate_limit: 100/min
`
	_, err := f.publish(t, f.wsA, f.owner, manifest)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("hook-block"))
	must(t, err)
	id := f.ident(t, f.alice, f.wsA)

	cases := []struct {
		action string
		host   string
	}{
		{"loopback", "127.0.0.1"},
		{"meta", "169.254.169.254"},
		{"private", "10.0.0.1"},
	}
	for _, tc := range cases {
		if _, err := f.s.RunAction(ctx, app.ID, tc.action, nil, id, nil); err == nil {
			t.Fatalf("expected error for %s", tc.action)
		}
		_, _, details, httpSt := latestWebhookCallAudit(t, f)
		if details["outcome"] != "denied" || details["host"] != tc.host || httpSt == nil || *httpSt < 400 {
			t.Fatalf("%s audit: http=%v meta=%+v", tc.action, httpSt, details)
		}
		if _, ok := details["error"]; ok {
			t.Fatalf("must not store error text: %+v", details)
		}
	}
}

func TestWebhookCallAuditRedirectBlocked(t *testing.T) {
	f := setup(t)
	f.s.Cfg.WebhookAllow = nil
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	must(t, f.s.ReplaceAllowlist(ctx, "webhook", "instance", "", "", f.owner.ID, []string{"127.0.0.1"}))
	_, err := f.publish(t, f.wsA, f.owner, `
manifest: 1
name: Hook Redirect
slug: hook-redirect
actions:
  - id: hop
    kind: call_webhook
    request:
      method: GET
      url: "`+srv.URL+`/start"
    rate_limit: 100/min
`)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("hook-redirect"))
	must(t, err)
	if _, err := f.s.RunAction(ctx, app.ID, "hop", nil, f.ident(t, f.alice, f.wsA), nil); err == nil {
		t.Fatal("expected redirect block")
	}
	if hits != 1 {
		t.Fatalf("expected one hop to redirect, got %d", hits)
	}
	_, _, details, httpSt := latestWebhookCallAudit(t, f)
	if details["outcome"] != "denied" || httpSt == nil || *httpSt != 403 {
		t.Fatalf("audit: http=%v meta=%+v", httpSt, details)
	}
}

func TestWebhookCallAuditAfterCommitPerAttempt(t *testing.T) {
	f := setup(t)
	eventsOutbox(f)
	f.s.Cfg.WebhookAllow = []string{"127.0.0.1"}
	var mu sync.Mutex
	statuses := []int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch len(statuses) {
		case 0:
			w.WriteHeader(502)
		default:
			w.WriteHeader(204)
		}
		statuses = append(statuses, 1)
	}))
	defer srv.Close()
	scope := vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}
	_, err := f.s.Vault.Put(ctx, scope, "sig", vault.PutInput{Value: []byte("k"), Kind: "generic", AppsMayUse: boolPtr(true)})
	must(t, err)
	slug := createAppWithManifest(t, f, "hook-out-audit", "secrets:\n  - name: sig\n")
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug(slug))
	must(t, err)
	ev := events.Event{
		ID: "ev-out-audit", WorkspaceID: f.wsA.ID, AppID: app.ID, Type: "touch.after_commit",
		Delivery: &events.EventDelivery{Webhook: &events.EventWebhook{
			Method: "POST", URL: srv.URL + "/h", Body: []byte(`{}`), Sign: "sig", AppSlug: slug, ActionID: "touch",
		}},
	}
	if err := f.s.deliverEventWebhook(ctx, ev, 1); err == nil {
		t.Fatal("first attempt should fail")
	}
	if err := f.s.deliverEventWebhook(ctx, ev, 2); err != nil {
		t.Fatal(err)
	}
	if n := countWebhookCallAudits(t, f); n != 2 {
		t.Fatalf("want 2 audit rows, got %d", n)
	}
	_, actorName, details, _ := latestWebhookCallAudit(t, f)
	if actorName != "system" || details["attempt"] != float64(2) || details["outcome"] != "ok" {
		t.Fatalf("second attempt: actor=%q meta=%+v", actorName, details)
	}
}
