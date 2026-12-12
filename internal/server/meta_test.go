package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/cell"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/google/uuid"
)

const metaInboundApp = `
manifest: 1
name: Meta inbound
slug: meta-inbound
toolchain: "2026.10"
secrets:
  - name: meta_hook
    optional: true
tables:
  events:
    columns:
      account_id: { type: text, required: true }
      delivery_id: { type: text, required: true }
      event: { type: json, required: true }
    rls:
      select: "true"
      insert: "true"
actions:
  - id: meta_event
    kind: insert_data
    table: events
    hook: { secret: meta_hook }
    args:
      account_id: {}
      delivery_id: {}
      event: { type: json }
integrations:
  - provider: meta
    action: meta_event
`

const metaSendApp = `
manifest: 1
name: Meta send
slug: meta-send
toolchain: "2026.10"
permissions: [integrations:send]
`

const metaNoPermApp = `
manifest: 1
name: Meta no permission
slug: meta-noperm
toolchain: "2026.10"
`

// publishForTest publishes yaml into ws-a as the owner.
func publishForTest(t *testing.T, e *env, yaml string) {
	t.Helper()
	orgID := org.ID(uuid.MustParse(e.org))
	pctx := org.WithContext(ctx, orgID)
	perms, err := rbac.Effective(pctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	must(t, err)
	_, err = e.svc.Publish(pctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml),
		Bundle: []byte("export default function App(){return null}"), ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
}

func TestMetaInboundDeliveredOnce(t *testing.T) {
	e := setup(t)
	publishForTest(t, e, metaInboundApp)
	orgID := org.ID(uuid.MustParse(e.org))
	ictx := org.WithContext(context.Background(), orgID)
	var schema string
	must(t, e.svc.DB.QueryRow(ictx, `select schema_name from flutics.apps where slug = 'meta-inbound'`).Scan(&schema))
	d := cell.IntegrationDelivery{Provider: "meta", AccountID: "1784", DeliveryID: "d1",
		Event: json.RawMessage(`{"id":"1784","messaging":[{"message":{"mid":"m1","text":"hi"}}]}`)}
	for i := 0; i < 2; i++ {
		must(t, e.server.handleMetaEvent(ictx, orgID, d))
	}
	d.DeliveryID, d.Event = "d2", json.RawMessage(`{"id":"1784","messaging":[]}`)
	must(t, e.server.handleMetaEvent(ictx, orgID, d))
	var n int
	must(t, e.svc.DB.QueryRow(ictx, `select count(*) from `+manifest.QuoteIdent(schema)+`.events`).Scan(&n))
	if n != 2 {
		t.Fatalf("stored %d events, want 2 (the retry must not duplicate)", n)
	}
}

func TestMetaSendRequiresAppPermission(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	var slug string
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claims, err := cell.VerifyOrgUserAssertion(tok, map[string]ed25519.PublicKey{"cell-a": pub}, "https://login.test", "integrations:send", time.Now())
		if err != nil || claims.Org != slug {
			t.Errorf("assertion: %v %+v", err, claims)
		}
		if r.URL.Path != "/integrations/meta/messages" {
			t.Errorf("path: %s", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		var in map[string]string
		_ = json.Unmarshal(body, &in)
		if in["account_id"] != "1784" || in["recipient_id"] != "42" || in["text"] != "hello" {
			t.Errorf("body: %s", body)
		}
		_, _ = io.WriteString(w, `{"message_id":"m1"}`)
	}))
	defer broker.Close()

	e := setup(t)
	cfg := &e.svc.Cfg
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	cfg.Cell.CPIssuer = "https://login.test"
	cfg.Cell.CPAdminOrigin = broker.URL
	cfg.Cell.CellID = "cell-a"
	cfg.Cell.BillingAssertionKey = base64.RawURLEncoding.EncodeToString(priv.Seed())
	must(t, e.svc.DB.QueryRow(org.WithSystem(ctx), `select slug from flutics.orgs where id = $1`, e.org).Scan(&slug))
	e.host = slug + ".cells.test"
	// The org middleware captures the base domain when the handler is built.
	e.srv.Config.Handler = e.server.Handler()
	publishForTest(t, e, metaSendApp)
	publishForTest(t, e, metaNoPermApp)

	owner := e.login("owner")
	var tok struct {
		Token string `json:"token"`
	}
	if st := owner.do("POST", scopedAppAPI("ws-a", "meta-send", "/token"), nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	var out struct {
		MessageID string `json:"message_id"`
	}
	if st := rt.do("POST", scopedAppAPI("ws-a", "meta-send", "/integrations/meta/messages"),
		map[string]any{"account_id": "1784", "recipient_id": "42", "text": "hello"}, &out); st != 200 || out.MessageID != "m1" {
		t.Fatalf("send: %d %+v", st, out)
	}
	if st := rt.do("POST", scopedAppAPI("ws-a", "meta-noperm", "/integrations/meta/messages"),
		map[string]any{"account_id": "1784", "recipient_id": "42", "text": "hello"}, nil); st != 403 {
		t.Fatalf("app without permission: %d", st)
	}
	if st := rt.do("POST", scopedAppAPI("ws-a", "meta-send", "/integrations/meta/messages"),
		map[string]any{"account_id": "1784", "recipient_id": "42", "text": strings.Repeat("x", 1001)}, nil); st != 422 {
		t.Fatalf("oversized text: %d", st)
	}
	viewer := e.login("viewer")
	var vtok struct {
		Token string `json:"token"`
	}
	if st := viewer.do("POST", scopedAppAPI("ws-a", "meta-send", "/token"), nil, &vtok); st != 200 {
		t.Fatalf("viewer token: %d", st)
	}
	vrt := e.anon()
	vrt.bearer = vtok.Token
	if st := vrt.do("POST", scopedAppAPI("ws-a", "meta-send", "/integrations/meta/messages"),
		map[string]any{"account_id": "1784", "recipient_id": "42", "text": "hello"}, nil); st != 403 {
		t.Fatalf("user without apps:execute: %d", st)
	}
}
