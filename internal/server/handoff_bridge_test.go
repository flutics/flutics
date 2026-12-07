package server

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
)

func TestHandoffBridgePageCSPAndBody(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "handoff_bridge")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.InsecureCookies = true
	svc := core.New(pool, st, cfg)
	if _, err := pool.Exec(org.WithSystem(context.Background()), `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active')`, uuid.New().String()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv := New(svc)
	srv.mountCellAdmin(mux)
	h := srv.middleware(srv.orgMiddleware(mux))
	req := httptest.NewRequest(http.MethodGet, "/_cell/v1/session/handoff", nil)
	req.Host = "acme.flutics.com"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d", rr.Code)
	}
	csp := rr.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("handoff CSP must allow inline script: %q", csp)
	}
	body := rr.Body.String()
	if !strings.Contains(body, `id="f"`) || !strings.Contains(body, "Signing in") {
		t.Fatalf("bridge HTML: %q", body)
	}
}

func TestHandoffBridgeToShell(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "handoff_shell")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.Cell.CellID = "e2e"
	cfg.InsecureCookies = true
	dir := t.TempDir()
	idx := filepath.Join(dir, "index.html")
	if err := os.WriteFile(idx, []byte(`<!doctype html><html><body><div id="root"></div></body></html>`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.WebDir = dir
	pub, priv, _ := ed25519.GenerateKey(nil)
	keys, _ := json.Marshal(map[string]string{"k1": base64.RawURLEncoding.EncodeToString(pub)})
	cfg.Cell.CPPublicKeysJSON = string(keys)
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	acmeID := uuid.New()
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'democell','Demo Cell','active')`, acmeID.String()); err != nil {
		t.Fatal(err)
	}
	handler := New(svc).Handler()
	now := time.Now()
	claims := map[string]any{
		"iss": cfg.Cell.CPIssuer, "aud": "https://democell.flutics.com",
		"sub": uuid.New().String(), "email": "owner@example.com",
		"org": "democell", "org_id": acmeID.String(),
		"iat": now.Unix(), "exp": now.Add(60 * time.Second).Unix(),
		"jti": uuid.New().String(),
	}
	jws := signHandoffJWS(priv, claims)
	post := httptest.NewRequest(http.MethodPost, "http://democell.flutics.com/_cell/v1/session/handoff", strings.NewReader("t="+jws))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.Host = "democell.flutics.com"
	post.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, post)
	if rr.Code != http.StatusSeeOther {
		t.Fatalf("handoff post: %d %s", rr.Code, rr.Body.String())
	}
	var sessCookie *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == "flutics_session" {
			sessCookie = c
		}
	}
	if sessCookie == nil || sessCookie.Value == "" {
		t.Fatal("no session cookie")
	}
	get := httptest.NewRequest(http.MethodGet, "http://democell.flutics.com/", nil)
	get.Host = "democell.flutics.com"
	get.AddCookie(sessCookie)
	rr = httptest.NewRecorder()
	handler.ServeHTTP(rr, get)
	if rr.Code != http.StatusOK {
		t.Fatalf("shell: %d", rr.Code)
	}
	b, _ := io.ReadAll(rr.Body)
	if !strings.Contains(string(b), `id="root"`) {
		t.Fatalf("shell body: %s", b)
	}
}
