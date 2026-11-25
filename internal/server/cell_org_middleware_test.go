package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgMiddlewareCellModeOffSetsDefaultOrg(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_mw_off")
	cfg.Cell.Mode = false
	svc := core.New(pool, st, cfg)
	s := New(svc)
	var got string
	h := s.orgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := org.FromContext(r.Context())
		if !ok {
			t.Fatal("missing org")
		}
		got = id.String()
	}))
	req := httptest.NewRequest("GET", "/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if got != org.DefaultID.String() {
		t.Fatalf("got org %s", got)
	}
}

func TestOrgMiddlewareCellModeOn(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_mw_on")
	ctx := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, pool, ctx)
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	svc := core.New(pool, st, cfg)
	s := New(svc)
	other, _ := org.ParseID("00000000-0000-0000-0000-000000000010")
	_, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict (slug) do update set status='active'`, other.String())
	if err != nil {
		t.Fatal(err)
	}
	h := s.orgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))

	cases := []struct {
		host string
		code int
		err  string
	}{
		{"acme.cells.test", 204, ""},
		{"www.cells.test", 404, ""},
		{"missing.cells.test", 404, "not_found"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = tc.host
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != tc.code {
			t.Fatalf("%s: status %d body %s", tc.host, rr.Code, rr.Body.String())
		}
		if tc.err != "" {
			var body map[string]string
			_ = json.Unmarshal(rr.Body.Bytes(), &body)
			if body["error"] != tc.err {
				t.Fatalf("%s: error %q", tc.host, body["error"])
			}
		}
	}
	_, err = pool.Exec(ctx, `update flutics.orgs set status='suspended' where slug='acme'`)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "acme.cells.test"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 403 {
		t.Fatalf("suspended: %d %s", rr.Code, rr.Body.String())
	}
	var body map[string]string
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if body["error"] != "org_suspended" {
		t.Fatalf("got %q", body["error"])
	}
}

func TestSessionOrgMismatch401(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_mw_sess")
	ctx := org.WithContext(context.Background(), org.DefaultID)
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	cfg.InsecureCookies = true
	svc := core.New(pool, st, cfg)
	s := New(svc)
	orgA, _ := org.ParseID("00000000-0000-0000-0000-000000000012")
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000011")
	_, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict do nothing`, orgA.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'beta','Beta','active') on conflict do nothing`, orgB.String())
	if err != nil {
		t.Fatal(err)
	}
	u, err := svc.CreateUser(ctx, org.DefaultID.String(), "u@test", "u", "correct-horse-1", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	sessCtx := core.WithRequestOrg(org.WithContext(ctx, org.DefaultID), &core.RequestOrg{Org: org.Org{ID: orgB, Slug: "beta", Status: org.StatusActive}})
	raw, _, err := svc.CreateSession(sessCtx, u.ID, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	chain := s.orgMiddleware(s.sessionOrgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })))
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "acme.cells.test"
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: raw})
	rr := httptest.NewRecorder()
	chain.ServeHTTP(rr, req)
	if rr.Code != 401 {
		t.Fatalf("status %d", rr.Code)
	}
}

func TestOrgHostParseUnit(t *testing.T) {
	t.Parallel()
	if _, ok := orgHostSlug("bad.example", "cells.test"); ok {
		t.Fatal("expected false")
	}
}

func cellOrgMiddlewareHarness(t *testing.T) (*Server, context.Context, org.ID) {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "cell_host_"+t.Name())
	ctx := org.WithContext(context.Background(), org.DefaultID)
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	svc := core.New(pool, st, cfg)
	acme, _ := org.ParseID("00000000-0000-0000-0000-000000000022")
	_, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict (slug) do update set status='active'`, acme.String())
	if err != nil {
		t.Fatal(err)
	}
	return New(svc), ctx, acme
}

func TestCellHostRoutingActiveOrg(t *testing.T) {
	s, ctx, _ := cellOrgMiddlewareHarness(t)
	h := s.orgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := core.RequestOrgFrom(r.Context()); !ok {
			t.Fatal("missing request org")
		}
		w.WriteHeader(204)
	}))
	for _, host := range []string{"acme.cells.test", "ACME.CELLS.TEST:18080"} {
		for _, path := range []string{"/", "/api/v1/me", "/mcp"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = host
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != 204 {
				t.Fatalf("%s %s: %d", host, path, rr.Code)
			}
		}
	}
	_, _ = ctx, s
}

func TestCellHealthzBypassesHostResolution(t *testing.T) {
	s, _, _ := cellOrgMiddlewareHarness(t)
	h := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Host = "127.0.0.1:8080"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || rr.Body.String() != "ok" {
		t.Fatalf("healthz: %d %q", rr.Code, rr.Body.String())
	}
}

func TestCellAdminHealthAuth(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_admin_health")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	tok := "cell-admin-secret-token--------"
	sum := sha256.Sum256([]byte(tok))
	cfg.Cell.AdminTokenSHA256 = hex.EncodeToString(sum[:])
	svc := core.New(pool, st, cfg)
	srv := httptest.NewServer(New(svc).Handler())
	t.Cleanup(srv.Close)
	withTok := httptest.NewRequest(http.MethodGet, srv.URL+"/_cell/v1/health", nil)
	withTok.Host = "127.0.0.1:8080"
	withTok.Header.Set("Authorization", "Bearer "+tok)
	rr := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, withTok)
	if rr.Code != 200 {
		t.Fatalf("with token: %d", rr.Code)
	}
	noTok := httptest.NewRequest(http.MethodGet, srv.URL+"/_cell/v1/health", nil)
	noTok.Host = "127.0.0.1:8080"
	rr = httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, noTok)
	if rr.Code != 401 {
		t.Fatalf("no token: %d", rr.Code)
	}
}

func TestCellHostNotFoundHTMLAndJSON(t *testing.T) {
	s, _, _ := cellOrgMiddlewareHarness(t)
	h := s.orgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	badHosts := []string{"unknown.cells.test", "cells.test", "a.b.cells.test", "login.cells.test", "www.cells.test"}
	for _, host := range badHosts {
		htmlReq := httptest.NewRequest(http.MethodGet, "/", nil)
		htmlReq.Host = host
		htmlReq.Header.Set("Accept", "text/html")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, htmlReq)
		if rr.Code != 404 || !strings.Contains(rr.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("%s html: %d ct=%s", host, rr.Code, rr.Header().Get("Content-Type"))
		}
		jsonReq := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		jsonReq.Host = host
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, jsonReq)
		if rr.Code != 404 {
			t.Fatalf("%s api: %d", host, rr.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		if body["error"] != "not_found" {
			t.Fatalf("%s: %q", host, body["error"])
		}
	}
}

func TestCellHostSuspendedHTMLAndJSON(t *testing.T) {
	s, ctx, _ := cellOrgMiddlewareHarness(t)
	pool := s.Svc.DB
	if _, err := pool.Exec(ctx, `update flutics.orgs set status='suspended' where slug='acme'`); err != nil {
		t.Fatal(err)
	}
	h := s.orgMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	htmlReq := httptest.NewRequest(http.MethodGet, "/", nil)
	htmlReq.Host = "acme.cells.test"
	htmlReq.Header.Set("Accept", "text/html")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, htmlReq)
	if rr.Code != 403 || !strings.Contains(rr.Body.String(), "org_suspended") {
		t.Fatalf("html: %d %s", rr.Code, rr.Body.String())
	}
	for _, path := range []string{"/api/v1/me", "/mcp"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "acme.cells.test"
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != 403 {
			t.Fatalf("%s: %d", path, rr.Code)
		}
		var body map[string]string
		_ = json.Unmarshal(rr.Body.Bytes(), &body)
		if body["error"] != "org_suspended" {
			t.Fatalf("%s: %q", path, body["error"])
		}
	}
}

func TestCellTenantOriginAllowed(t *testing.T) {
	s, _, _ := cellOrgMiddlewareHarness(t)
	slug, _ := org.ParseSlug("acme")
	ro := &core.RequestOrg{Org: org.Org{Slug: slug}}
	withOrg := func(host, origin string, insecure bool) *http.Request {
		s.Svc.Cfg.InsecureCookies = insecure
		req := httptest.NewRequest(http.MethodPost, "/api/v1/me", nil)
		req.Host = host
		req.Header.Set("Origin", origin)
		return req.WithContext(core.WithRequestOrg(req.Context(), ro))
	}
	if !s.originAllowed(withOrg("acme.cells.test", "https://acme.cells.test", false)) {
		t.Fatal("expected acme https origin")
	}
	if !s.originAllowed(withOrg("acme.cells.test:18080", "http://acme.cells.test:18080", true)) {
		t.Fatal("expected acme http origin with port")
	}
	if s.originAllowed(withOrg("acme.cells.test", "https://beta.cells.test", false)) {
		t.Fatal("beta must be rejected")
	}
	if s.originAllowed(withOrg("acme.cells.test", "https://evil.example", false)) {
		t.Fatal("evil must be rejected")
	}
}
