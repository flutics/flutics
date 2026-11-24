package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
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
	_, err := pool.Exec(ctx, `insert into meadow.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict (slug) do update set status='active'`, other.String())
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
	_, err = pool.Exec(ctx, `update meadow.orgs set status='suspended' where slug='acme'`)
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
	_, err := pool.Exec(ctx, `insert into meadow.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict do nothing`, orgA.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `insert into meadow.orgs (id, slug, name, status) values ($1,'beta','Beta','active') on conflict do nothing`, orgB.String())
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
