package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/storage"
)

func TestEventLog(t *testing.T) {
	f := setup(t)
	bus := f.s.InitEvents(events.NewInProcess())
	bus.Start(ctx)
	_, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("notes"))
	must(t, err)
	_, err = f.s.RunAction(ctx, app.ID, "create_note", map[string]any{"body": "hello"}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	bus.Stop() // drains the in-process queue

	evs, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{})
	must(t, err)
	types := map[string]*EventRow{}
	for _, e := range evs {
		types[e.Type] = e
	}
	pub, act := types["app.published"], types["action.executed"]
	if pub == nil || act == nil {
		t.Fatalf("events: %+v", evs)
	}
	if pub.App != "notes" || pub.Actor != "owner@t.test" || act.Actor != "alice@t.test" {
		t.Fatalf("app/actor: %+v %+v", pub, act)
	}
	var p map[string]any
	json.Unmarshal(act.Payload, &p)
	if p["action"] != "create_note" || p["rows"] != float64(1) {
		t.Fatalf("payload %s", act.Payload)
	}
	only, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{Type: "action.*"})
	must(t, err)
	if len(only) != 1 || only[0].Type != "action.executed" {
		t.Fatalf("type filter: %+v", only)
	}
	if got, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{Q: "create_note"}); err != nil || len(got) != 1 {
		t.Fatalf("search: %v %+v", err, got)
	}
	if got, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{Q: act.ID}); err != nil || len(got) != 1 || got[0].ID != act.ID {
		t.Fatalf("search by id: %v %+v", err, got)
	}
	if _, err := f.s.ListEvents(ctx, f.wsA.ID, EventFilter{Q: "zzzzzzzz-zzzz-zzzz-zzzz-zzzzzzzzzzzz"}); err != nil {
		t.Fatalf("uuid-shaped non-uuid search must not error: %v", err)
	}
	// The Q filter's ilike is served by these trigram indexes (migration 0070).
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from pg_indexes where schemaname = 'flutics' and tablename = 'events'
		and indexname in ('events_payload_trgm', 'events_actor_trgm') and indexdef like '%gin_trgm_ops%'`).Scan(&n))
	if n != 2 {
		t.Fatalf("trigram indexes on events: found %d, want 2", n)
	}
	one, err := f.s.GetEvent(ctx, f.wsA.ID, act.ID)
	if err != nil || one.ID != act.ID {
		t.Fatalf("get: %v", err)
	}
	if _, err := f.s.GetEvent(ctx, f.wsB.ID, act.ID); err != ErrNotFound {
		t.Fatalf("event visible from another workspace: %v", err)
	}
	if other, _ := f.s.ListEvents(ctx, f.wsB.ID, EventFilter{}); len(other) != 0 {
		t.Fatalf("workspace isolation: %+v", other)
	}
}

func TestCallWebhookIsSigned(t *testing.T) {
	f := setup(t)
	var mu sync.Mutex
	var gotSig, gotBody, gotDelivery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		gotSig, gotBody, gotDelivery = r.Header.Get(auth.SignatureHeader), string(b), r.Header.Get("Flutics-Delivery")
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer srv.Close()
	t.Setenv("FLUTICS_SECRET_HOOK", "whsec_unit")
	_, err := f.publish(t, f.wsA, f.owner, `
manifest: 1
name: Hooks
slug: hooks
actions:
  - id: ping
    kind: call_webhook
    request:
      url: "`+srv.URL+`/in"
      sign: hook
      headers: { Flutics-Signature: forged }
      body: { vendor: "{{args.vendor}}", by: "{{user.email}}" }
    args:
      vendor: { type: text, max_length: 50 }
    rate_limit: 100/min
  - id: ping_default
    kind: call_webhook
    request:
      url: "`+srv.URL+`/in"
      body: { n: 1 }
    rate_limit: 100/min
`)
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("hooks"))
	must(t, err)
	res, err := f.s.RunAction(ctx, app.ID, "ping", map[string]any{"vendor": "Acme"}, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	if res.Status != 204 {
		t.Fatalf("status %d", res.Status)
	}
	mu.Lock()
	if err := auth.VerifyWebhook("whsec_unit", gotSig, []byte(gotBody), 0); err != nil {
		t.Fatalf("signature %q over %s: %v", gotSig, gotBody, err)
	}
	if !strings.Contains(gotBody, `"vendor":"Acme"`) || gotDelivery == "" {
		t.Fatalf("body %s delivery %q", gotBody, gotDelivery)
	}
	mu.Unlock()

	// Without request.sign the server-wide signing secret applies.
	f.s.Cfg.WebhookSigning = "whsec_default"
	_, err = f.s.RunAction(ctx, app.ID, "ping_default", nil, f.ident(t, f.alice, f.wsA), nil)
	must(t, err)
	mu.Lock()
	if err := auth.VerifyWebhook("whsec_default", gotSig, []byte(gotBody), 0); err != nil {
		t.Fatalf("default signature: %v", err)
	}
	mu.Unlock()

	// A missing named secret refuses to send unsigned.
	os.Unsetenv("FLUTICS_SECRET_HOOK")
	if _, err := f.s.RunAction(ctx, app.ID, "ping", map[string]any{"vendor": "x"}, f.ident(t, f.alice, f.wsA), nil); status(err) != 500 {
		t.Fatalf("want 500 without signing secret, got %v", err)
	}
}

func TestStorageSettingSecretsAreWriteOnly(t *testing.T) {
	f := setup(t)
	f.s.Store = storage.NewDynamic(f.s.Store)
	// A stored s3 config with sealed secrets: the API view must never contain them.
	sec, _ := json.Marshal(map[string]string{"s3.access_key_id": "AKIAEXAMPLE1234", "s3.secret_access_key": "super-secret-value"})
	enc, err := auth.NewKeyRing(f.s.Cfg.Secret, "").Seal(sec)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, secrets_enc) values ('storage', $1, $2)
		on conflict (key) do update set config = excluded.config, secrets_enc = excluded.secrets_enc`,
		map[string]any{"kind": "s3", "s3": map[string]any{"bucket": "b", "region": "eu-central-1"}}, enc)
	must(t, err)
	v, err := f.s.GetSetting(ctx, SettingStorage)
	must(t, err)
	out, _ := json.Marshal(v)
	if strings.Contains(string(out), "super-secret-value") || strings.Contains(string(out), "AKIAEXAMPLE1234") {
		t.Fatalf("secret leaked: %s", out)
	}
	if !v.Secrets["s3.secret_access_key"].Set || v.Secrets["s3.access_key_id"].Hint != "…1234" || v.Source != "settings" {
		t.Fatalf("secret state: %+v", v)
	}
	var raw []byte
	must(t, f.s.DB.QueryRow(ctx, `select config::text::bytea from flutics.instance_settings where key = 'storage'`).Scan(&raw))
	if strings.Contains(string(raw), "secret") {
		t.Fatalf("plaintext config holds a secret: %s", raw)
	}
	// Invalid config: test reports the error, save refuses.
	r, err := f.s.TestSetting(ctx, SettingStorage, SettingInput{Config: map[string]any{"kind": "s3", "s3": map[string]any{}}})
	must(t, err)
	if r.OK || r.Error == "" {
		t.Fatalf("test of empty bucket: %+v", r)
	}
	if _, err := f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: map[string]any{"kind": "s3", "s3": map[string]any{}}}, f.owner.ID); status(err) != 400 {
		t.Fatalf("want 400, got %v", err)
	}
	// Local storage saves and swaps the active backend; reset returns to the environment.
	dir := t.TempDir()
	v, err = f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: map[string]any{"kind": "local", "path": dir}}, f.owner.ID)
	must(t, err)
	if !strings.Contains(v.Active, dir) {
		t.Fatalf("active %q", v.Active)
	}
	v, err = f.s.ResetSetting(ctx, SettingStorage, f.owner.ID)
	must(t, err)
	if v.Source != "env" {
		t.Fatalf("after reset: %+v", v)
	}
	if !f.s.IsInstanceAdmin(ctx, f.owner.ID) || f.s.IsInstanceAdmin(ctx, f.alice.ID) {
		t.Fatal("instance admin = owner only")
	}
}

// TestStorageSettingMinIO saves S3 settings against a real S3-compatible
// endpoint (MinIO on :9000 by default) and checks secrets are kept when left blank.
func TestStorageSettingMinIO(t *testing.T) {
	ep := os.Getenv("FLUTICS_TEST_S3_ENDPOINT")
	if ep == "" {
		ep = "http://127.0.0.1:9000"
	}
	if c, err := net.DialTimeout("tcp", strings.TrimPrefix(strings.TrimPrefix(ep, "http://"), "https://"), 500*time.Millisecond); err != nil {
		t.Skipf("no S3 endpoint at %s", ep)
	} else {
		c.Close()
	}
	key, secret := os.Getenv("FLUTICS_TEST_S3_ACCESS_KEY_ID"), os.Getenv("FLUTICS_TEST_S3_SECRET_ACCESS_KEY")
	if key == "" {
		key, secret = "minioadmin", "minioadmin"
	}
	client := s3.New(s3.Options{Region: "us-east-1", BaseEndpoint: aws.String(ep), UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider(key, secret, "")})
	client.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String("flutics-settings-test")})

	f := setup(t)
	f.s.Store = storage.NewDynamic(f.s.Store)
	cfg := map[string]any{"kind": "s3", "s3": map[string]any{"bucket": "flutics-settings-test", "region": "us-east-1", "endpoint": ep, "path_style": true,
		"access_key_id": key, "secret_access_key": secret, "prefix": "flutics"}}
	r, err := f.s.TestSetting(ctx, SettingStorage, SettingInput{Config: cfg})
	must(t, err)
	if !r.OK {
		t.Fatalf("test: %+v", r)
	}
	bad := map[string]any{"kind": "s3", "s3": map[string]any{"bucket": "flutics-settings-test", "region": "us-east-1", "endpoint": ep, "path_style": true,
		"access_key_id": key, "secret_access_key": "wrong-secret"}}
	if r, _ := f.s.TestSetting(ctx, SettingStorage, SettingInput{Config: bad}); r.OK {
		t.Fatal("wrong secret passed the connection test")
	}
	if _, err := f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: bad}, f.owner.ID); status(err) != 422 {
		t.Fatalf("want 422, got %v", err)
	}
	v, err := f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: cfg}, f.owner.ID)
	must(t, err)
	if !strings.HasPrefix(v.Active, "s3://flutics-settings-test/flutics") {
		t.Fatalf("active %q", v.Active)
	}
	// Bundles now go to S3.
	must(t, f.s.Store.Put(ctx, "probe/app.js", []byte("x"), "text/javascript"))
	if _, err := client.HeadObject(context.Background(), &s3.HeadObjectInput{Bucket: aws.String("flutics-settings-test"), Key: aws.String("flutics/probe/app.js")}); err != nil {
		t.Fatalf("object not in bucket: %v", err)
	}
	// Re-save with blank secrets (what the UI sends): stored secrets are kept.
	blank := map[string]any{"kind": "s3", "s3": map[string]any{"bucket": "flutics-settings-test", "region": "us-east-1", "endpoint": ep, "path_style": true, "prefix": "flutics2"}}
	if _, err := f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: blank}, f.owner.ID); err != nil {
		t.Fatalf("re-save with kept secrets: %v", err)
	}
	// Clearing the secrets falls back to the default credential chain, which has none here.
	if _, err := f.s.SaveSetting(ctx, SettingStorage, SettingInput{Config: blank, ClearSecrets: []string{"s3.access_key_id", "s3.secret_access_key"}}, f.owner.ID); err == nil {
		t.Log("cleared secrets still connected (ambient AWS credentials present)")
	}
	f.s.ResetSetting(ctx, SettingStorage, f.owner.ID)
}
