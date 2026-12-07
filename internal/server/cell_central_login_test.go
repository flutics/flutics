package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
)

func TestCentralLoginRedirect(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "central_login_redirect")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.InsecureCookies = true
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<div id="root"></div>`), 0o644)
	cfg.WebDir = dir
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	acmeID := uuid.New()
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'democell','Demo Cell','active')`, acmeID.String()); err != nil {
		t.Fatal(err)
	}
	handler := New(svc).Handler()

	req := httptest.NewRequest(http.MethodGet, "http://democell.flutics.com/w/main/home", nil)
	req.Host = "democell.flutics.com"
	req.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d", rr.Code)
	}
	loc := rr.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://login.flutics.com") {
		t.Fatalf("location=%q", loc)
	}
	if !strings.Contains(loc, "org=democell") || !strings.Contains(loc, "return=") {
		t.Fatalf("location=%q", loc)
	}
	if strings.Contains(loc, "//evil") {
		t.Fatal("open redirect")
	}
}

func TestCentralLoginRedirect_openRedirectBlocked(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "central_login_open")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.WebDir = t.TempDir()
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'xcell','X','active')`, uuid.New().String()); err != nil {
		t.Fatal(err)
	}
	handler := New(svc).Handler()
	req := httptest.NewRequest(http.MethodGet, "http://xcell.flutics.com//evil.com", nil)
	req.Host = "xcell.flutics.com"
	req.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	loc := rr.Header().Get("Location")
	u, err := url.Parse(loc)
	// The mux cleans "//evil.com" with a 307/308 to the same-origin path "/evil.com"; that is safe.
	redirected := rr.Code == http.StatusFound || rr.Code == http.StatusMovedPermanently ||
		rr.Code == http.StatusTemporaryRedirect || rr.Code == http.StatusPermanentRedirect
	if !redirected || loc == "" || err != nil || strings.Contains(loc, "evil.com") && u.Host != "" {
		t.Fatalf("open redirect: location=%q", loc)
	}
	// Either the central login with return=/ or the mux's same-origin path cleaning.
	if u.Host == "login.flutics.com" && !strings.Contains(loc, "return=%2F") {
		t.Fatalf("location=%q", loc)
	}
}

func TestCLIAuthorizeCellUnauthenticatedRedirectsCentralLogin(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cli_authorize_central")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	cfg.InsecureCookies = true
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	acmeID := uuid.New()
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active')`, acmeID.String()); err != nil {
		t.Fatal(err)
	}
	handler := New(svc).Handler()
	redirectURI := "http://127.0.0.1:54321/callback"
	path := "/cli/authorize?redirect_uri=" + url.QueryEscape(redirectURI) +
		"&state=" + strings.Repeat("s", 32) +
		"&code_challenge=" + pkceChallenge(testPKCEVerifier)
	req := httptest.NewRequest(http.MethodGet, "http://acme.flutics.com"+path, nil)
	req.Host = "acme.flutics.com"
	req.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d", rr.Code)
	}
	loc := rr.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://login.flutics.com") {
		t.Fatalf("location=%q", loc)
	}
	if !strings.Contains(loc, "org=acme") || !strings.Contains(loc, "return=") {
		t.Fatalf("location=%q", loc)
	}
}

func TestCentralLoginAPIStill401(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "central_login_api")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.Cell.CPIssuer = "https://login.flutics.com"
	svc := core.New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'xcell','X','active')`, uuid.New().String()); err != nil {
		t.Fatal(err)
	}
	handler := New(svc).Handler()
	req := httptest.NewRequest(http.MethodGet, "http://xcell.flutics.com/api/v1/me", nil)
	req.Host = "xcell.flutics.com"
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		b, _ := io.ReadAll(rr.Body)
		t.Fatalf("api me: %d %s", rr.Code, b)
	}
}
