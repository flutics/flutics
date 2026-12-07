package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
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
	hc := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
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
	r.Header.Set("X-Forwarded-Proto", "https") // same public origin as the authorize request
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
	must(t, e.svc.EnsureBuiltinsAllOrgs(sys))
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
		if err := e.svc.EnsureDefaultWorkspace(ctx, oid, u.ID); err != nil {
			t.Fatal(err)
		}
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

func cellStartSSO(t *testing.T, e *env, host, path string) (*http.Client, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	req.Host = host
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("sso login %s: %d", path, resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		t.Fatal("missing IdP redirect")
	}
	return hc, loc
}

func cellIdPCallback(t *testing.T, hc *http.Client, idpAuthorize string) string {
	t.Helper()
	resp, err := hc.Get(idpAuthorize)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("idp authorize: %d", resp.StatusCode)
	}
	cb := resp.Header.Get("Location")
	u, err := url.Parse(cb)
	if err != nil {
		t.Fatal(err)
	}
	return u.RequestURI()
}

func TestCellSSOOrgIsolation(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")

	idpA := newFakeOIDC(t)
	idpA.clientID = "cell-org-a"
	idpA.email = "sso-a@test"
	idpB := newFakeOIDC(t)
	idpB.clientID = "cell-org-b"
	idpB.email = "sso-b@test"

	ctxA := core.WithRequestOrg(org.WithContext(context.Background(), org.DefaultID), &core.RequestOrg{Org: org.Org{ID: org.DefaultID, Slug: org.Slug(slugA), Status: org.StatusActive}})
	ctxB := core.WithRequestOrg(org.WithContext(context.Background(), orgB), &core.RequestOrg{Org: org.Org{ID: orgB, Slug: org.Slug(slugB), Status: org.StatusActive}})
	for _, pair := range []struct {
		ctx context.Context
		idp *fakeOIDC
		iss string
	}{
		{ctxA, idpA, idpA.base},
		{ctxB, idpB, idpB.base},
	} {
		if err := e.svc.PutIdP(pair.ctx, "", &core.IdPConfig{
			Issuer: pair.iss, ClientID: pair.idp.clientID, ClientSecret: pair.idp.clientSecret, Enabled: true, JIT: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	hc, loc := cellStartSSO(t, e, hostA, "/sso/_/login")
	if !strings.HasPrefix(loc, idpA.base) {
		t.Fatalf("org A login should use A IdP, got %s", loc)
	}
	if strings.Contains(loc, idpB.base) || strings.Contains(loc, "cell-org-b") {
		t.Fatalf("org A redirect must not reference B IdP: %s", loc)
	}
	uidp, _ := url.Parse(loc)
	if uidp.Query().Get("client_id") != idpA.clientID {
		t.Fatalf("client_id: %q", uidp.Query().Get("client_id"))
	}
	cbPath := cellIdPCallback(t, hc, loc)
	if !strings.Contains(cbPath, "state=") {
		t.Fatalf("callback missing state: %s", cbPath)
	}

	req, _ := http.NewRequest("GET", e.srv.URL+cbPath, nil)
	req.Host = hostB
	resp, err := hc.Do(req)
	must(t, err)
	expectLoginError(t, resp)

	hc2, locB := cellStartSSO(t, e, hostB, "/sso/_/login")
	if !strings.HasPrefix(locB, idpB.base) {
		t.Fatalf("org B login should use B IdP, got %s", locB)
	}
	_ = hc2
}
