package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func cellHost(slug, base string) string { return slug + "." + base }

func (e *env) scimAt(path, host, tok, method string, body any) int {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r, _ := http.NewRequest(method, e.srv.URL+path, bytes.NewReader(b))
	if host != "" {
		r.Host = host
	}
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/scim+json")
	}
	resp, err := http.DefaultClient.Do(r)
	must(e.t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

func cellLogin(t *testing.T, e *env, host, email string) (*http.Client, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	b, _ := json.Marshal(map[string]string{"email": email, "password": pw})
	r, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/login", bytes.NewReader(b))
	r.Host = host
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", e.srv.URL)
	resp, err := hc.Do(r)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login %s @ %s: %d", email, host, resp.StatusCode)
	}
	var out struct {
		CSRF string `json:"csrf_token"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	return hc, out.CSRF
}

func cellPostJSON(t *testing.T, hc *http.Client, e *env, host, path, csrf string, in any, out any) int {
	t.Helper()
	b, _ := json.Marshal(in)
	r, _ := http.NewRequest("POST", e.srv.URL+path, bytes.NewReader(b))
	r.Host = host
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", e.srv.URL)
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := hc.Do(r)
	must(t, err)
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func setupCellTwoOrgs(t *testing.T) (e *env, slugA, slugB string) {
	t.Helper()
	serverDBMu.Lock()
	t.Cleanup(func() { serverDBMu.Unlock() })
	pool, cfg, st := testdb.Open(t, "cell_id")
	cfg.DisableRateLimit = true
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.test"
	cfg.InsecureCookies = true
	e = &env{t: t, users: map[string]*core.User{}}
	mux := http.NewServeMux()
	e.srv = httptest.NewServer(mux)
	cfg.PublicURL = e.srv.URL
	e.svc = core.New(pool, st, cfg)
	e.svc.Limiter.Disabled = true
	s := New(e.svc)
	e.server = s
	mux.Handle("/", s.Handler())
	t.Cleanup(func() { e.srv.Close() })
	must(t, e.svc.EnsureInstanceAdmins(org.WithContext(context.Background(), org.DefaultID)))

	sys := org.WithSystem(context.Background())
	slugA = "default"
	slugB = "acme"
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,$2,'Acme','active') on conflict (slug) do update set status='active'`, orgB.String(), slugB); err != nil {
		t.Fatal(err)
	}
	for label, oid := range map[string]org.ID{"a": org.DefaultID, "b": orgB} {
		ctx := org.WithContext(context.Background(), oid)
		u, err := e.svc.CreateUser(ctx, oid.String(), label+"-admin@test", label, pw, "local", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(sys, `update flutics.users set is_instance_admin = true where id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		e.users[label] = u
	}
	return e, slugA, slugB
}

func TestOrgPathSCIMWhenCellOff404(t *testing.T) {
	e := setup(t)
	if st := e.scimAt("/orgs/acme/scim/v2/ServiceProviderConfig", "", "flt_scim_x", "GET", nil); st != 404 {
		t.Fatalf("cell off: want 404, got %d", st)
	}
}

func TestCellSCIMOrgIsolation(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	ctxA := org.WithContext(context.Background(), org.DefaultID)
	ctxB := core.WithRequestOrg(org.WithContext(context.Background(), orgB), &core.RequestOrg{Org: org.Org{ID: orgB, Slug: org.Slug(slugB), Status: org.StatusActive}})
	tokA, err := e.svc.CreateSCIMToken(ctxA, "", e.users["a"].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	tokB, err := e.svc.CreateSCIMToken(ctxB, "", e.users["b"].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st := e.scimAt("/scim/v2/ServiceProviderConfig", hostB, tokB, "GET", nil); st != 200 {
		t.Fatalf("host B: %d", st)
	}
	if st := e.scimAt("/scim/v2/ServiceProviderConfig", hostB, tokA, "GET", nil); st != 401 {
		t.Fatalf("cross-org host: want 401, got %d", st)
	}
	if st := e.scimAt("/orgs/"+slugB+"/scim/v2/ServiceProviderConfig", "", tokB, "GET", nil); st != 200 {
		t.Fatalf("path B: %d", st)
	}
	if st := e.scimAt("/orgs/"+slugB+"/scim/v2/ServiceProviderConfig", hostA, tokB, "GET", nil); st != 404 {
		t.Fatalf("host/path mismatch: %d", st)
	}
}

func TestCellSSOOrgIsolationState(t *testing.T) {
	e, _, slugB := setupCellTwoOrgs(t)
	idp := newFakeOIDC(t)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	ctxB := core.WithRequestOrg(org.WithContext(context.Background(), orgB), &core.RequestOrg{Org: org.Org{ID: orgB, Slug: org.Slug(slugB), Status: org.StatusActive}})
	if err := e.svc.PutIdP(ctxB, "", &core.IdPConfig{Issuer: idp.base, ClientID: idp.clientID, ClientSecret: idp.clientSecret, Enabled: true, JIT: true}); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", e.srv.URL+"/orgs/"+slugB+"/sso/_/login", nil)
	req.Host = cellHost(slugB, e.svc.Cfg.Cell.BaseDomain)
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("sso login: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc == "" || idp.base == "" {
		t.Fatal("missing redirect")
	}
}
