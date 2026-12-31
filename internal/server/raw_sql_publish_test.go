package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/marketplace"
)

func publishMultipart(t *testing.T, c *client, man, bundle []byte, fields map[string]string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if man != nil {
		fw, _ := mw.CreateFormFile("manifest", "flutics.yaml")
		fw.Write(man)
	}
	if bundle != nil {
		fw, _ := mw.CreateFormFile("bundle", "app.js")
		fw.Write(bundle)
	}
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	mw.Close()
	resp := c.req("POST", "/api/v1/w/ws-a/apps/publish", &buf, mw.FormDataContentType())
	defer resp.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func rawSQLHTTPManifest(slug string) []byte {
	return []byte(`manifest: 1
name: Raw HTTP
slug: ` + slug + `
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - "select 1"
    rls:
      select: "true"
      insert: "true"
`)
}

func TestHTTPPublishRawSQLBuilderRefused(t *testing.T) {
	e := setup(t)
	builder := e.login("builder")
	st, _ := publishMultipart(t, builder, rawSQLHTTPManifest("raw-http-b"), []byte("x"), nil)
	if st != 403 {
		t.Fatalf("builder: %d", st)
	}
	st, _ = publishMultipart(t, builder, rawSQLHTTPManifest("raw-http-b2"), []byte("x"), map[string]string{"allow_raw_sql": "true"})
	if st != 403 {
		t.Fatalf("builder with flag: %d", st)
	}
}

func TestHTTPPublishRawSQLOwnerWithFlagOK(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	st, body := publishMultipart(t, owner, rawSQLHTTPManifest("raw-http-ok"), []byte("x"), map[string]string{"allow_raw_sql": "true"})
	if st != 201 && st != 200 {
		t.Fatalf("owner publish: %d %v", st, body)
	}
}

func TestHTTPPublishMarketplaceSignature(t *testing.T) {
	e, fake := marketplaceFakeEnv(t, true)
	builder := e.login("builder")
	man := rawSQLHTTPManifest("raw-http-mp")
	bun := []byte("export default function App(){return null}")
	sha, sig := marketplace.SignTestBundle(fake.priv, fake.kid, man, bun)
	_ = sha
	st, _ := publishMultipart(t, builder, man, bun, map[string]string{
		"marketplace_signature": sig,
		"marketplace_kid":       fake.kid,
	})
	if st != 201 && st != 200 {
		t.Fatalf("signed publish: %d", st)
	}
}

func TestHTTPPublishMarketplaceSignatureTampered(t *testing.T) {
	e, fake := marketplaceFakeEnv(t, true)
	builder := e.login("builder")
	man := rawSQLHTTPManifest("raw-http-bad")
	bun := []byte("export default function App(){return null}")
	_, sig := marketplace.SignTestBundle(fake.priv, fake.kid, man, bun)
	man[0] ^= 0xff
	st, _ := publishMultipart(t, builder, man, bun, map[string]string{
		"marketplace_signature": sig,
		"marketplace_kid":       fake.kid,
	})
	if st != 403 {
		t.Fatalf("tampered manifest: %d", st)
	}
}

func TestHTTPPublishMarketplaceWrongKid(t *testing.T) {
	e, fake := marketplaceFakeEnv(t, true)
	builder := e.login("builder")
	man := rawSQLHTTPManifest("raw-http-kid")
	bun := []byte("x")
	_, sig := marketplace.SignTestBundle(fake.priv, fake.kid, man, bun)
	st, _ := publishMultipart(t, builder, man, bun, map[string]string{
		"marketplace_signature": sig,
		"marketplace_kid":       "missing",
	})
	if st != 403 {
		t.Fatalf("wrong kid: %d", st)
	}
}

func TestHTTPPublishMarketplaceGarbageSignature(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	builder := e.login("builder")
	man := rawSQLHTTPManifest("raw-http-garbage")
	bun := []byte("x")
	st, _ := publishMultipart(t, builder, man, bun, map[string]string{
		"marketplace_signature": "not-a-signature",
		"marketplace_kid":       "k1",
	})
	if st != 403 {
		t.Fatalf("garbage sig: %d", st)
	}
}

func TestHTTPPublishDatasetRawSQLRefused(t *testing.T) {
	e := setup(t)
	owner := e.login("owner") // an instance admin: datasets have no raw SQL path at all
	body := []byte(`manifest: 1
kind: dataset
name: DS
slug: raw-ds
tables:
  items:
    columns: { title: { type: text } }
    hooks:
      - "select 1"
`)
	resp := owner.req("POST", "/api/v1/workspaces/ws-a/datasets?allow_raw_sql=true", bytes.NewReader(body), "application/yaml")
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 403 || !strings.Contains(string(b), "raw_sql_not_allowed") {
		t.Fatalf("dataset hooks: %d %s", resp.StatusCode, b)
	}
}

func TestHTTPPublishMCPTriggerRefused(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	st, body := publishMultipart(t, owner, rawSQLHTTPManifest("raw-http-mcp"), []byte("x"), map[string]string{
		"allow_raw_sql": "true",
		"trigger":       "mcp",
	})
	if st != 403 {
		t.Fatalf("mcp trigger: %d", st)
	}
	_ = body
}

func TestHTTPPublishManifestFieldBytesVerified(t *testing.T) {
	e, fake := marketplaceFakeEnv(t, true)
	builder := e.login("builder")
	manFile := rawSQLHTTPManifest("raw-http-field")
	manField := bytes.ReplaceAll(manFile, []byte("raw-http-field"), []byte("raw-http-other"))
	bun := []byte("x")
	_, sig := marketplace.SignTestBundle(fake.priv, fake.kid, manFile, bun)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("manifest", string(manField))
	fw, _ := mw.CreateFormFile("manifest", "flutics.yaml")
	fw.Write(manFile)
	fw2, _ := mw.CreateFormFile("bundle", "app.js")
	fw2.Write(bun)
	mw.WriteField("marketplace_signature", sig)
	mw.WriteField("marketplace_kid", fake.kid)
	mw.Close()
	resp := builder.req("POST", "/api/v1/w/ws-a/apps/publish", &buf, mw.FormDataContentType())
	defer resp.Body.Close()
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("file bytes published: %d %s", resp.StatusCode, b)
	}
	var slugs string
	must(t, e.svc.DB.QueryRow(ctx, `select coalesce(string_agg(slug, ','), '') from flutics.apps where slug like 'raw-http-%'`).Scan(&slugs))
	if slugs != "raw-http-field" {
		t.Fatalf("published %q, want the signed manifest", slugs)
	}
}

func TestHTTPPublishAuditRawSQL(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	st, _ := publishMultipart(t, owner, rawSQLHTTPManifest("raw-http-audit"), []byte("x"), map[string]string{"allow_raw_sql": "true"})
	if st != 201 && st != 200 {
		t.Fatalf("publish: %d", st)
	}
	var raw []byte
	must(t, e.svc.DB.QueryRow(ctx, `select details from flutics.audit_events where action = 'app.publish' and target_id = 'raw-http-audit' order by id desc limit 1`).Scan(&raw))
	if !strings.Contains(string(raw), "raw_sql_sha256") || !strings.Contains(string(raw), "instance_admin") {
		t.Fatalf("audit: %s", raw)
	}
	if st, _ := publishMultipart(t, owner, rawSQLHTTPManifest("raw-http-refused"), []byte("x"), nil); st != 403 {
		t.Fatalf("publish without the flag: %d", st)
	}
	must(t, e.svc.DB.QueryRow(ctx, `select details from flutics.audit_events where action = 'app.publish' and target_id = 'raw-http-refused' order by id desc limit 1`).Scan(&raw))
	if !strings.Contains(string(raw), "raw_sql_sha256") {
		t.Fatalf("refusal audit: %s", raw)
	}
}

func TestMarketplaceKeysUnavailable502(t *testing.T) {
	e := setup(t)
	e.svc.Cfg.MarketplaceURL = "http://127.0.0.1:1"
	e.server.mpFake = nil
	e.server.mpClient = nil
	e.server.mpInitErr = nil
	e.server.mpOnce = sync.Once{}
	owner := e.login("owner")
	man := rawSQLHTTPManifest("raw-http-nomp")
	bun := []byte("x")
	st, _ := publishMultipart(t, owner, man, bun, map[string]string{
		"marketplace_signature": "aa",
		"marketplace_kid":       "k1",
	})
	if st != 502 {
		t.Fatalf("keys down: %d", st)
	}
}
