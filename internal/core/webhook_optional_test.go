package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/vault"
)

// An optional after_commit webhook is skipped (not retried, not dead-lettered)
// while its secret is unset, a required one fails with a recognisable error,
// and retries of one event reuse the event id as Flutics-Delivery.
func TestOptionalWebhookAndStableDeliveryID(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	var hits, ids []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, r.URL.Path)
		ids = append(ids, r.Header.Get("Flutics-Delivery"))
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer srv.Close()
	scope := vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}
	put := func() {
		_, err := f.s.Vault.Put(ctx, scope, "hub_key", vault.PutInput{Value: []byte("k"), Kind: "generic", AppsMayUse: boolPtr(true)})
		must(t, err)
	}
	put()
	slug := createAppWithManifest(t, f, "opt-hook", "secrets:\n  - name: hub_key\n")
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug(slug))
	must(t, err)
	ev := func(id string, optional bool) events.Event {
		return events.Event{ID: id, WorkspaceID: f.wsA.ID, AppID: app.ID, Type: "x.after_commit", Delivery: &events.EventDelivery{Webhook: &events.EventWebhook{
			Method: "POST", URL: srv.URL + "/h", Body: []byte(`{}`), Sign: "hub_key", AppSlug: slug, Optional: optional,
		}}}
	}

	must(t, f.s.deliverEventWebhook(ctx, ev("ev-1", true), 1))
	must(t, f.s.deliverEventWebhook(ctx, ev("ev-1", true), 2))
	if len(hits) != 2 || ids[0] != "ev-1" || ids[1] != "ev-1" {
		t.Fatalf("retries must reuse the event id: hits=%v ids=%v", hits, ids)
	}

	must(t, f.s.Vault.Delete(ctx, scope, "hub_key"))
	before := len(hits)
	if err := f.s.deliverEventWebhook(ctx, ev("ev-2", true), 1); err != nil {
		t.Fatalf("optional webhook with unset secret must be skipped, got %v", err)
	}
	if err := f.s.deliverEventWebhook(ctx, ev("ev-3", false), 1); err == nil {
		t.Fatal("required webhook with unset secret must fail")
	}
	if len(hits) != before {
		t.Fatalf("nothing may be sent while the secret is unset: %v", hits)
	}
}

// A secret declared optional does not block publishing; a plain one still does.
func TestOptionalSecretPublishes(t *testing.T) {
	f := setup(t)
	createAppWithManifest(t, f, "opt-secret", "secrets:\n  - name: later_key\n    optional: true\n")
	_, err := f.s.Publish(context.Background(), PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte("manifest: 1\nname: req-secret\nslug: req-secret\nversion: 1.0.0\nsecrets:\n  - name: later_key\n"),
		Bundle: []byte("export default function App(){return null}"), ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test",
	})
	if err == nil {
		t.Fatal("a required secret that is not in the vault must still block publish")
	}
}
