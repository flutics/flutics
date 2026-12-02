package server

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/vault"
)

const fixtureHookYAML = `
manifest: 1
name: Hook Fixture
slug: fixture-hook
secrets:
  - name: intake_secret
tables:
  inbound:
    columns:
      msg: { type: text, required: true, max_length: 200 }
    rls:
      select: "current_user_kind() = 'internal'"
      insert: "current_user_kind() = 'hook'"
actions:
  - id: ingest
    kind: transaction
    args:
      msg: { type: text, required: true }
    mutations:
      - kind: insert
        table: inbound
        args:
          msg: ":msg"
    hook:
      secret: intake_secret
  - id: plain
    kind: insert_data
    table: inbound
    args:
      msg: { type: text, required: true }
`

func hookPost(t *testing.T, e *env, id string, body []byte, sig string, hdr map[string]string) int {
	t.Helper()
	r, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/public/w/ws-a/apps/fixture-hook/hooks/"+id, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if sig != "" {
		r.Header.Set(auth.SignatureHeader, sig)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(r)
	must(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestSignedHookAction(t *testing.T) {
	e := setup(t)
	yes := true
	scope := vault.Scope{Kind: "workspace", WorkspaceID: e.wsA.ID}
	_, err := e.svc.Vault.Put(ctx, scope, "intake_secret", vault.PutInput{Value: []byte("hook-secret-1"), Kind: "generic", AppsMayUse: &yes})
	must(t, err)
	publishPublicForm(t, e, fixtureHookYAML)
	const secret = "hook-secret-1"
	body := []byte(`{"args":{"msg":"hello"}}`)
	rows := func() int {
		app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-hook")
		schema, err := core.AppSchemaName(app.ID)
		must(t, err)
		var n int
		must(t, e.svc.DB.QueryRow(ctx, `select count(*) from `+schema+`.inbound`).Scan(&n))
		return n
	}
	sign := func(sec string, ts int64, b []byte) string { return auth.SignWebhook(sec, ts, b) }
	now := time.Now().Unix()

	// Secret removed after publish: the hook stays dormant.
	must(t, e.svc.Vault.Delete(ctx, scope, "intake_secret"))
	if st := hookPost(t, e, "ingest", body, sign(secret, now, body), nil); st != 401 {
		t.Fatalf("unset secret: want 401, got %d", st)
	}
	_, err = e.svc.Vault.Put(ctx, scope, "intake_secret", vault.PutInput{Value: []byte(secret), Kind: "generic", AppsMayUse: &yes})
	must(t, err)

	for name, c := range map[string]struct {
		id, sig string
		body    []byte
	}{
		"missing signature":  {"ingest", "", body},
		"wrong secret":       {"ingest", sign("other", now, body), body},
		"tampered body":      {"ingest", sign(secret, now, body), []byte(`{"args":{"msg":"evil"}}`)},
		"replayed timestamp": {"ingest", sign(secret, now-3600, body), body},
		"non-hook action":    {"plain", sign(secret, now, body), body},
		"unknown action":     {"nope", sign(secret, now, body), body},
	} {
		if st := hookPost(t, e, c.id, c.body, c.sig, nil); st != 401 {
			t.Errorf("%s: want 401, got %d", name, st)
		}
	}
	if n := rows(); n != 0 {
		t.Fatalf("rejected calls wrote %d rows", n)
	}

	good := sign(secret, time.Now().Unix(), body)
	if st := hookPost(t, e, "ingest", body, good, map[string]string{"Idempotency-Key": "k1"}); st != 200 {
		t.Fatalf("valid hook: want 200, got %d", st)
	}
	if st := hookPost(t, e, "ingest", body, good, map[string]string{"Idempotency-Key": "k1"}); st != 200 {
		t.Fatalf("idempotent replay: want 200, got %d", st)
	}
	if n := rows(); n != 1 {
		t.Fatalf("idempotency key must dedupe: %d rows", n)
	}

	// Hook-only: ordinary callers cannot run it, the hook identity cannot run anything else.
	admin := e.login("admin")
	if st := admin.do("POST", scopedAppAPI("ws-a", "fixture-hook", "/actions/ingest"), map[string]any{"args": map[string]any{"msg": "x"}}, nil); st != 403 {
		t.Fatalf("member running a hook action: want 403, got %d", st)
	}
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-hook")
	if _, err := e.svc.RunAction(ctx, app.ID, "plain", map[string]any{"msg": "x"}, core.HookIdentity(), nil); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("hook identity running a normal action: %v", err)
	}
	if _, err := e.svc.RunQuery(ctx, app.ID, "nope", map[string]any{}, core.HookIdentity()); err == nil {
		t.Fatal("hook identity must not run queries")
	}
}
