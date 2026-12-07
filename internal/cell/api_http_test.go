package cell

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/orgdek"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
)

func cellHarness(t *testing.T, cellMode bool) (*httptest.Server, string, *core.Service, ed25519.PrivateKey) {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "cell_http")
	if c, err := config.LoadCell(); err == nil {
		cfg.Cell = c
	}
	cfg.Cell.Mode = cellMode
	cfg.Cell.BaseDomain = "cells.test"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.Cell.CellID = "test-cell"
	adminPlain := "cell-admin-secret-token--------"
	sum := sha256.Sum256([]byte(adminPlain))
	cfg.Cell.AdminTokenSHA256 = hex.EncodeToString(sum[:])
	pub, priv, _ := ed25519.GenerateKey(nil)
	keys, _ := json.Marshal(map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)})
	cfg.Cell.CPPublicKeysJSON = string(keys)
	cfg.InsecureCookies = true
	svc := core.New(pool, st, cfg)
	tok, err := ParseAdminTokenSHA256(cfg.Cell.AdminTokenSHA256)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Admin{Svc: svc, TokenSHA256: tok}).Mount(mux, cellMode)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, adminPlain, svc, priv
}

func authReq(method, url, tok string, body []byte) *http.Request {
	var r *http.Request
	if body != nil {
		r = httptest.NewRequest(method, url, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, url, nil)
	}
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	return r
}

func errCode(t *testing.T, rr *httptest.ResponseRecorder) ErrorCode {
	t.Helper()
	var b ErrBody
	if err := json.Unmarshal(rr.Body.Bytes(), &b); err != nil {
		t.Fatalf("body %q: %v", rr.Body.String(), err)
	}
	return b.Error
}

func TestCellAdminHTTP(t *testing.T) {
	srv, tok, svc, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000020")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	for _, path := range []string{"/_cell/v1/health", "/_cell/v1/orgs", "/_cell/v1/orgs/acme"} {
		rr := do(authReq("GET", srv.URL+path, "", nil))
		if rr.Code != 401 || errCode(t, rr) != ErrUnauthorized {
			t.Fatalf("%s: %d", path, rr.Code)
		}
	}
	if c := do(authReq("GET", srv.URL+"/_cell/v1/health", tok, nil)).Code; c != 200 {
		t.Fatalf("health: %d", c)
	}
	if c := do(authReq("GET", srv.URL+"/_cell/v1/orgs/missing", tok, nil)).Code; c != 404 {
		t.Fatalf("missing: %d", c)
	}
	body, _ := json.Marshal(PutOrgBody{ID: acmeID.String(), Name: "Acme"})
	rr := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body)).Code != 200 {
		t.Fatal("idempotent put")
	}
	ctx := org.WithContext(org.WithSystem(t.Context()), acmeID)
	testdb.AssertNonSuperuser(t, svc.DB, ctx)
	var n int
	if err := svc.DB.QueryRow(ctx, `select count(*) from flutics.workspaces where org_id = $1 and slug = 'default'`, acmeID.String()).Scan(&n); err != nil || n != 1 {
		t.Fatalf("default workspace: count=%d err=%v", n, err)
	}
	other, _ := json.Marshal(PutOrgBody{ID: uuid.New().String(), Name: "X"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, other)).Code; c != 409 {
		t.Fatalf("conflict: %d", c)
	}
}

func signJWS(t *testing.T, priv ed25519.PrivateKey, claims map[string]any) string {
	t.Helper()
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","kid":"k1"}`))
	payload, _ := json.Marshal(claims)
	pay := base64.RawURLEncoding.EncodeToString(payload)
	sigInput := hdr + "." + pay
	return sigInput + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(sigInput)))
}

func TestHandoffHTTP(t *testing.T) {
	srv, _, svc, priv := cellHarness(t, true)
	ctx := org.WithContext(t.Context(), org.DefaultID)
	testdb.AssertNonSuperuser(t, svc.DB, ctx)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000020")
	if _, err := svc.DB.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict do nothing`, acmeID.String()); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := map[string]any{
		"iss": "https://login.flutics.com", "aud": "https://acme.cells.test",
		"sub": "00000000-0000-0000-0000-000000000099", "email": "u@example.com",
		"org": "acme", "org_id": acmeID.String(),
		"iat": now.Unix(), "exp": now.Add(30 * time.Second).Unix(),
		"jti": "00000000-0000-0000-0000-000000000088",
	}
	post := func(jws string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", srv.URL+"/_cell/v1/session/handoff", strings.NewReader("t="+jws))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Host = "acme.cells.test"
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	if c := post(signJWS(t, priv, base)).Code; c != 303 {
		t.Fatalf("handoff: %d", c)
	}
	if c := post(signJWS(t, priv, base)).Code; c != 401 {
		t.Fatalf("replay: %d", c)
	}
	long := map[string]any{}
	for k, v := range base {
		long[k] = v
	}
	long["jti"] = uuid.New().String()
	long["exp"] = now.Add(90 * time.Second).Unix()
	if c := post(signJWS(t, priv, long)).Code; c != 401 {
		t.Fatalf("lifetime: %d", c)
	}
}

func TestCellOffAllAdmin404(t *testing.T) {
	srv, tok, _, _ := cellHarness(t, false)
	rr := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, authReq("GET", srv.URL+"/_cell/v1/health", tok, nil))
	if rr.Code != 404 {
		t.Fatalf("off: %d", rr.Code)
	}
}

func TestDeprovisionOrgHTTP(t *testing.T) {
	srv, tok, svc, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000020")
	betaID, _ := org.ParseID("00000000-0000-0000-0000-000000000021")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	put := func(slug, id, name string) {
		body, _ := json.Marshal(PutOrgBody{ID: id, Name: name})
		rr := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/"+slug, tok, body))
		if rr.Code != 200 {
			t.Fatalf("put %s: %d %s", slug, rr.Code, rr.Body.String())
		}
	}
	put("acme", acmeID.String(), "Acme")
	put("beta", betaID.String(), "Beta")
	if c := do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/deprovision", tok, nil)).Code; c != 204 {
		t.Fatalf("deprovision: %d", c)
	}
	if do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/deprovision", tok, nil)).Code != 204 {
		t.Fatal("idempotent deprovision")
	}
	if do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme", tok, nil)).Code != 404 {
		t.Fatal("acme should be gone")
	}
	if do(authReq("GET", srv.URL+"/_cell/v1/orgs/beta", tok, nil)).Code != 200 {
		t.Fatal("beta should remain")
	}
	if c := do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/deprovision", "", nil)).Code; c != 401 {
		t.Fatalf("unauth: %d", c)
	}
	sys := org.WithSystem(t.Context())
	var n int
	if err := svc.DB.QueryRow(org.WithContext(sys, acmeID), `select count(*) from flutics.workspaces where org_id = $1`, acmeID.String()).Scan(&n); err != nil || n != 0 {
		t.Fatalf("acme workspaces: %d err=%v", n, err)
	}
	if err := svc.DB.QueryRow(org.WithContext(sys, betaID), `select count(*) from flutics.workspaces where org_id = $1`, betaID.String()).Scan(&n); err != nil || n != 1 {
		t.Fatalf("beta workspaces: %d err=%v", n, err)
	}
}

func TestRotateOrgDEKHTTP(t *testing.T) {
	kek, err := orgdek.EphemeralKEK()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUTICS_CELL_MASTER_KEY", base64.StdEncoding.EncodeToString(kek.Current[:]))
	t.Setenv("FLUTICS_CELL_MODE", "true")
	t.Setenv("FLUTICS_CELL_BASE_DOMAIN", "cells.test")
	srv, tok, _, _ := cellHarness(t, true)
	cell, _ := config.LoadCell()
	if !cell.KEKConfigured {
		t.Fatal("kek not configured")
	}
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	acmeID := uuid.New().String()
	body, _ := json.Marshal(PutOrgBody{ID: acmeID, Name: "Acme"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body)).Code; c != 200 {
		t.Fatalf("put: %d", c)
	}
	if c := do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/rotate-dek", tok, nil)).Code; c != 204 {
		t.Fatalf("rotate: %d", c)
	}
	if c := do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/rotate-dek", tok, nil)).Code; c != 204 {
		t.Fatal("idempotent rotate")
	}
	if c := do(authReq("POST", srv.URL+"/_cell/v1/orgs/acme/rotate-dek", "", nil)).Code; c != 401 {
		t.Fatalf("unauth rotate: %d", c)
	}
}
