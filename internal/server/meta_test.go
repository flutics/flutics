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
	"sync/atomic"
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

	// A failed action must not leave a delivery marker behind: the retry runs it.
	table := manifest.QuoteIdent(schema) + ".events"
	_, err := e.svc.DB.Exec(ictx, `alter table `+table+` rename to events_meta_off`)
	must(t, err)
	d.DeliveryID, d.Event = "d3", json.RawMessage(`{"id":"1784","messaging":[]}`)
	if err := e.server.handleMetaEvent(ictx, orgID, d); err == nil {
		t.Fatal("a missing table must fail the delivery")
	}
	var marked int
	must(t, e.svc.DB.QueryRow(ictx, `select count(*) from flutics.integration_events where delivery_id = 'd3'`).Scan(&marked))
	if marked != 0 {
		t.Fatalf("failed delivery was marked processed (%d rows)", marked)
	}
	_, err = e.svc.DB.Exec(ictx, `alter table `+manifest.QuoteIdent(schema)+`.events_meta_off rename to events`)
	must(t, err)
	must(t, e.server.handleMetaEvent(ictx, orgID, d))
	must(t, e.svc.DB.QueryRow(ictx, `select count(*) from `+table).Scan(&n))
	if n != 3 {
		t.Fatalf("retry after failure stored %d events, want 3", n)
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
	_, err := e.svc.DB.Exec(org.WithSystem(ctx), `insert into flutics.meta_accounts (org_id, account_id, workspace_id) values ($1,'1784',$2)`, e.org, e.wsA.ID)
	must(t, err)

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

	// A share lets the outsider open the app but not send an external message.
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := e.login("admin").do("POST", scopedAppAPI("ws-a", "meta-send", "/shares"),
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("share: %d", st)
	}
	var stok struct {
		Token string `json:"token"`
	}
	if st := e.login("outsider").do("POST", scopedAppAPI("ws-a", "meta-send", "/token"), nil, &stok); st != 200 {
		t.Fatalf("share token: %d", st)
	}
	srt := e.anon()
	srt.bearer = stok.Token
	if st := srt.do("POST", scopedAppAPI("ws-a", "meta-send", "/integrations/meta/messages"),
		map[string]any{"account_id": "1784", "recipient_id": "42", "text": "hello"}, nil); st != 403 {
		t.Fatalf("share recipient sent a message: %d", st)
	}
}

func TestMetaConnectRoutes(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	var disconnected string
	var listed atomic.Value // the broker's account list
	listed.Store(`[{"account_id":"9999","name":"other"},{"account_id":"5555","name":"legacy"}]`)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		perm := "integrations:manage"
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if _, err := cell.VerifyOrgUserAssertion(tok, map[string]ed25519.PublicKey{"cell-a": pub}, "https://login.test", perm, time.Now()); err != nil {
			t.Errorf("assertion for %s: %v", r.URL.Path, err)
		}
		switch r.URL.Path {
		case "/integrations/meta/connect":
			_, _ = io.WriteString(w, `{"url":"https://broker.test/meta/start?s=1"}`)
		case "/integrations/meta/connections":
			_, _ = io.WriteString(w, `{"connections":`+listed.Load().(string)+`}`)
		case "/integrations/meta/disconnect":
			body, _ := io.ReadAll(r.Body)
			disconnected = string(body)
			_, _ = io.WriteString(w, `{}`)
		default:
			t.Errorf("path: %s", r.URL.Path)
		}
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
	var slug string
	must(t, e.svc.DB.QueryRow(org.WithSystem(ctx), `select slug from flutics.orgs where id = $1`, e.org).Scan(&slug))
	e.host = slug + ".cells.test"
	e.srv.Config.Handler = e.server.Handler()
	publishForTest(t, e, metaSendApp)
	publishForTest(t, e, metaNoPermApp)
	// Another workspace already owns 9999.
	_, err := e.svc.DB.Exec(org.WithSystem(ctx), `insert into flutics.meta_accounts (org_id, account_id, workspace_id) values ($1,'9999',$2)`, e.org, e.wsB.ID)
	must(t, err)

	appToken := func(user, app string) *client {
		var tok struct {
			Token string `json:"token"`
		}
		if st := e.login(user).do("POST", scopedAppAPI("ws-a", app, "/token"), nil, &tok); st != 200 {
			t.Fatalf("token: %d", st)
		}
		rt := e.anon()
		rt.bearer = tok.Token
		return rt
	}
	rt := appToken("owner", "meta-send")
	path := func(app, route string) string { return scopedAppAPI("ws-a", app, "/integrations/meta/"+route) }

	// Nothing is bound or listed before a connect: not the foreign account, not the legacy one.
	var list struct {
		Connections []map[string]string `json:"connections"`
	}
	if st := rt.do("POST", path("meta-send", "connections"), map[string]any{}, &list); st != 200 || len(list.Connections) != 0 {
		t.Fatalf("list before connect: %d %+v", st, list)
	}
	var started struct {
		URL string `json:"url"`
	}
	if st := rt.do("POST", path("meta-send", "connect"), map[string]any{}, &started); st != 200 || started.URL != "https://broker.test/meta/start?s=1" {
		t.Fatalf("connect: %d %+v", st, started)
	}
	// Accounts that already existed stay unclaimed even after a connect.
	if st := rt.do("POST", path("meta-send", "connections"), map[string]any{}, &list); st != 200 || len(list.Connections) != 0 {
		t.Fatalf("list after connect without approval: %d %+v", st, list)
	}
	// The user approves at Meta: the new account is bound, token fields dropped.
	listed.Store(`[{"account_id":"9999","name":"other"},{"account_id":"5555","name":"legacy"},{"account_id":"1784","name":"shop","access_token":"SECRET"}]`)
	var raw map[string]any
	if st := rt.do("POST", path("meta-send", "connections"), map[string]any{}, &raw); st != 200 {
		t.Fatalf("list: %d", st)
	}
	b, _ := json.Marshal(raw)
	if string(b) != `{"connections":[{"account_id":"1784","name":"shop"}]}` {
		t.Fatalf("list leaked or mis-bound: %s", b)
	}

	// Another workspace's account can be neither sent from nor disconnected.
	if st := rt.do("POST", path("meta-send", "messages"), map[string]any{"account_id": "9999", "recipient_id": "42", "text": "hi"}, nil); st != 404 {
		t.Fatalf("send from a foreign account: %d", st)
	}
	if st := rt.do("POST", path("meta-send", "disconnect"), map[string]any{"account_id": "9999"}, nil); st != 404 || disconnected != "" {
		t.Fatalf("foreign disconnect: %d %q", st, disconnected)
	}
	// An unowned legacy account can be disconnected (to be connected again).
	if st := rt.do("POST", path("meta-send", "disconnect"), map[string]any{"account_id": "5555"}, nil); st != 200 || disconnected != `{"account_id":"5555"}` {
		t.Fatalf("legacy disconnect: %d %q", st, disconnected)
	}
	if st := rt.do("POST", path("meta-send", "disconnect"), map[string]any{"account_id": "1784"}, nil); st != 200 || disconnected != `{"account_id":"1784"}` {
		t.Fatalf("disconnect: %d %q", st, disconnected)
	}
	if st := rt.do("POST", path("meta-send", "messages"), map[string]any{"account_id": "1784", "recipient_id": "42", "text": "hi"}, nil); st != 404 {
		t.Fatalf("send after disconnect: %d", st)
	}

	// Gating: no manifest permission, no apps:execute.
	for _, route := range []string{"connect", "connections", "disconnect"} {
		if st := appToken("owner", "meta-noperm").do("POST", path("meta-noperm", route), map[string]any{"account_id": "1784"}, nil); st != 403 {
			t.Fatalf("%s without the permission: %d", route, st)
		}
		if st := appToken("viewer", "meta-send").do("POST", path("meta-send", route), map[string]any{"account_id": "1784"}, nil); st != 403 {
			t.Fatalf("%s without apps:execute: %d", route, st)
		}
		if st := appToken("member", "meta-send").do("POST", path("meta-send", route), map[string]any{"account_id": "1784"}, nil); st != 403 {
			t.Fatalf("%s as a member who is not an organization administrator: %d", route, st)
		}
	}
}
