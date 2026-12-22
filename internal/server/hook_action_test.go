package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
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
	return hookPostWS(t, e, "ws-a", id, body, sig, hdr)
}

func hookPostWS(t *testing.T, e *env, wsSlug, id string, body []byte, sig string, hdr map[string]string) int {
	t.Helper()
	r, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/public/w/"+wsSlug+"/apps/fixture-hook/hooks/"+id, bytes.NewReader(body))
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

func hookAuditCount(t *testing.T, e *env, wsID string) int {
	t.Helper()
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'app.hook_call' and workspace_id = $1`, wsID).Scan(&n))
	return n
}

func latestHookAudit(t *testing.T, e *env, wsID string) (outcome string, details map[string]any, httpSt *int32) {
	t.Helper()
	var raw []byte
	var st *int32
	must(t, e.svc.DB.QueryRow(ctx, `select outcome, details, http_status from flutics.audit_events
		where action = 'app.hook_call' and workspace_id = $1 order by id desc limit 1`, wsID).
		Scan(&outcome, &raw, &st))
	details = map[string]any{}
	must(t, json.Unmarshal(raw, &details))
	return outcome, details, st
}

func assertHookAuditsLeakFree(t *testing.T, e *env, wsID, secret string, bodySnippet string) {
	t.Helper()
	rows, err := e.svc.DB.Query(ctx, `select coalesce(target_id,''), coalesce(app_slug,''), details::text
		from flutics.audit_events where action = 'app.hook_call' and workspace_id = $1`, wsID)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var targetID, appSlug, detailText string
		must(t, rows.Scan(&targetID, &appSlug, &detailText))
		blob := targetID + appSlug + detailText
		for _, needle := range []string{secret, bodySnippet, "Flutics-Signature", "v1,"} {
			if needle != "" && strings.Contains(blob, needle) {
				t.Fatalf("audit leak %q in %s", needle, blob)
			}
		}
	}
}

func publishHookFixture(t *testing.T, e *env, wsID, actorID string) {
	t.Helper()
	perms, _ := rbac.Effective(ctx, e.svc.DB, actorID, wsID)
	_, err := e.svc.Publish(ctx, core.PublishInput{
		WorkspaceID: wsID, ManifestYAML: []byte(fixtureHookYAML), Bundle: []byte("export default function App(){return null}"),
		ActorID: actorID, Perms: perms, Trigger: "test",
	})
	must(t, err)
}

func TestHookActionAudit(t *testing.T) {
	e := setup(t)
	yes := true
	scope := vault.Scope{Kind: "workspace", WorkspaceID: e.wsA.ID}
	const secret = "hook-secret-1"
	_, err := e.svc.Vault.Put(ctx, scope, "intake_secret", vault.PutInput{Value: []byte(secret), Kind: "generic", AppsMayUse: &yes})
	must(t, err)
	publishHookFixture(t, e, e.wsA.ID, e.users["admin"].ID)

	body := []byte(`{"args":{"msg":"hello"}}`)
	sign := func(sec string, ts int64, b []byte) string { return auth.SignWebhook(sec, ts, b) }
	now := time.Now().Unix()

	if st := hookPost(t, e, "ingest", body, sign("wrong-secret", now, body), nil); st != 401 {
		t.Fatalf("wrong secret: %d", st)
	}
	outcome, details, st := latestHookAudit(t, e, e.wsA.ID)
	if outcome != "denied" || st == nil || *st != 401 || details["reason"] != "invalid_signature" {
		t.Fatalf("wrong secret audit: outcome=%s details=%#v http=%v", outcome, details, st)
	}

	if st := hookPost(t, e, "ingest", body, sign(secret, now-3600, body), nil); st != 401 {
		t.Fatalf("stale ts: %d", st)
	}
	outcome, details, _ = latestHookAudit(t, e, e.wsA.ID)
	if outcome != "denied" || details["reason"] != "invalid_signature" {
		t.Fatalf("stale audit: %#v", details)
	}

	oversize := make([]byte, (1<<20)+1)
	if st := hookPost(t, e, "ingest", oversize, sign(secret, now, oversize), nil); st != 413 {
		t.Fatalf("oversize: %d", st)
	}
	outcome, details, st = latestHookAudit(t, e, e.wsA.ID)
	if outcome != "denied" || st == nil || *st != 413 || details["reason"] != "body_too_large" {
		t.Fatalf("oversize audit: outcome=%s details=%#v http=%v", outcome, details, st)
	}

	good := sign(secret, time.Now().Unix(), body)
	if st := hookPost(t, e, "ingest", body, good, nil); st != 200 {
		t.Fatalf("success: %d", st)
	}
	outcome, details, st = latestHookAudit(t, e, e.wsA.ID)
	if outcome != "ok" || details["outcome"] != "ok" {
		t.Fatalf("success audit: outcome=%s details=%#v", outcome, details)
	}

	assertHookAuditsLeakFree(t, e, e.wsA.ID, secret, "hello")

	// Cross-workspace: valid signature for ws-a must not audit ws-a when posted to ws-b.
	beforeCross := hookAuditCount(t, e, e.wsA.ID)
	scopeB := vault.Scope{Kind: "workspace", WorkspaceID: e.wsB.ID}
	_, err = e.svc.Vault.Put(ctx, scopeB, "intake_secret", vault.PutInput{Value: []byte("other-hook-secret"), Kind: "generic", AppsMayUse: &yes})
	must(t, err)
	publishHookFixture(t, e, e.wsB.ID, e.users["outsider"].ID)
	if st := hookPostWS(t, e, "ws-b", "ingest", body, good, nil); st != 401 {
		t.Fatalf("cross workspace: %d", st)
	}
	if after := hookAuditCount(t, e, e.wsA.ID); after != beforeCross {
		t.Fatalf("cross workspace wrote %d ws-a audits (was %d)", after, beforeCross)
	}
}
