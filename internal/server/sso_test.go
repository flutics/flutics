package server

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"golang.org/x/oauth2"
)

type fakeOIDC struct {
	t            *testing.T
	srv          *http.Server
	base         string
	key          *rsa.PrivateKey
	kid          string
	clientID     string
	clientSecret string
	groupsClaim  string
	groups       []string
	email        string
	emailVer     *bool
	upn          string
	prefUser     string
	name         string
	lastNonce    string
	forceNonce   string
	lastIDToken  string
}

func newFakeOIDC(t *testing.T) *fakeOIDC {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeOIDC{
		t: t, key: key, kid: "k1", clientID: "test-client", clientSecret: "test-secret",
		groupsClaim: "groups", email: "sso-new@t.test", name: "SSO User",
	}
	emailTrue := true
	f.emailVer = &emailTrue
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("/jwks", f.jwks)
	mux.HandleFunc("/authorize", f.authorize)
	mux.HandleFunc("/token", f.token)
	f.srv = &http.Server{Handler: mux}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go f.srv.Serve(ln)
	f.base = "http://" + ln.Addr().String()
	t.Cleanup(func() { ln.Close(); f.srv.Close() })
	return f
}

func (f *fakeOIDC) discovery(w http.ResponseWriter, r *http.Request) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer": f.base, "authorization_endpoint": f.base + "/authorize", "token_endpoint": f.base + "/token",
		"jwks_uri": f.base + "/jwks", "response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (f *fakeOIDC) jwks(w http.ResponseWriter, r *http.Request) {
	jwk := jose.JSONWebKey{Key: &f.key.PublicKey, KeyID: f.kid, Use: "sig", Algorithm: string(jose.RS256)}
	out, _ := json.Marshal(map[string]any{"keys": []jose.JSONWebKey{jwk}})
	w.Write(out)
}

func (f *fakeOIDC) authorize(w http.ResponseWriter, r *http.Request) {
	f.lastNonce = r.URL.Query().Get("nonce")
	redir := r.URL.Query().Get("redirect_uri")
	st := r.URL.Query().Get("state")
	u, _ := url.Parse(redir)
	q := u.Query()
	q.Set("code", "auth-code-1")
	q.Set("state", st)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (f *fakeOIDC) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	now := time.Now()
	nonce := f.lastNonce
	if f.forceNonce != "" {
		nonce = f.forceNonce
	}
	claims := map[string]any{
		"iss": f.base, "aud": f.clientID, "sub": "sub-1", "exp": now.Add(time.Hour).Unix(),
		"iat": now.Unix(), "nonce": nonce, "email": f.email, "name": f.name,
	}
	if f.emailVer != nil {
		claims["email_verified"] = *f.emailVer
	}
	if f.prefUser != "" {
		claims["preferred_username"] = f.prefUser
	}
	if f.upn != "" {
		claims["upn"] = f.upn
	}
	if f.groupsClaim != "" && len(f.groups) > 0 {
		claims[f.groupsClaim] = f.groups
	}
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, (&jose.SignerOptions{}).WithHeader("kid", f.kid))
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": raw,
	})
	f.lastIDToken = raw
}

func (e *env) configureSSO(t *testing.T, idp *fakeOIDC, extra map[string]any) {
	t.Helper()
	admin := e.login("admin")
	cfg := map[string]any{
		"issuer": idp.base, "client_id": idp.clientID, "client_secret": idp.clientSecret,
		"enabled": true, "jit": true, "groups_claim": idp.groupsClaim,
	}
	for k, v := range extra {
		cfg[k] = v
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("put sso: %d", st)
	}
}

func (e *env) ssoClient(t *testing.T) *client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &client{e: e, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin: e.srv.URL}
}

func (e *env) followSSOLogin(t *testing.T, c *client, wsSlug string) *http.Response {
	t.Helper()
	resp := c.req("GET", "/sso/"+wsSlug+"/login", nil, "")
	if resp.StatusCode != 302 {
		t.Fatalf("sso login: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	resp.Body.Close()
	resp2, err := c.hc.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	if resp2.StatusCode != 302 {
		body, _ := io.ReadAll(resp2.Body)
		resp2.Body.Close()
		t.Fatalf("idp authorize: %d %s", resp2.StatusCode, body)
	}
	cb := resp2.Header.Get("Location")
	resp2.Body.Close()
	if strings.HasPrefix(cb, e.srv.URL) {
		cb = strings.TrimPrefix(cb, e.srv.URL)
	} else {
		u, _ := url.Parse(cb)
		cb = u.RequestURI()
	}
	return c.req("GET", cb, nil, "")
}

func TestSSOHappyPathAndGroups(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	idp.email = "member@t.test"
	idp.groups = []string{"OidcA", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}
	e.configureSSO(t, idp, map[string]any{"jit": false})
	local, _ := e.svc.CreateGroup(ctx, e.wsA.ID, "LocalOnly", "", "local", nil)
	scimExt := "scim-g"
	scimG, _ := e.svc.CreateGroup(ctx, e.wsA.ID, "ScimGrp", "", "scim", &scimExt)
	must(t, e.svc.AddGroupMember(ctx, e.wsA.ID, local.ID, e.users["member"].ID))
	must(t, e.svc.AddGroupMember(ctx, e.wsA.ID, scimG.ID, e.users["member"].ID))

	c := e.ssoClient(t)
	resp := e.followSSOLogin(t, c, "ws-a")
	defer resp.Body.Close()
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "/w/ws-a") {
		t.Fatalf("callback redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var me map[string]any
	if st := c.do("GET", "/api/v1/me", nil, &me); st != 200 {
		t.Fatalf("session: %d", st)
	}
	u := e.users["member"]
	inOIDC, inLocal, inScim := 0, 0, 0
	gs, _ := e.svc.ListGroups(ctx, e.wsA.ID)
	for _, g := range gs {
		for _, m := range g.Members {
			if m.ID != u.ID {
				continue
			}
			switch g.Source {
			case "oidc":
				inOIDC++
			case "local":
				inLocal++
			case "scim":
				inScim++
			}
		}
	}
	if inOIDC != 2 || inLocal != 1 || inScim != 1 {
		t.Fatalf("memberships oidc=%d local=%d scim=%d", inOIDC, inLocal, inScim)
	}
	for _, g := range gs {
		if g.Source != "oidc" {
			continue
		}
		if g.ExternalID == nil || *g.ExternalID == "" {
			t.Fatalf("oidc group missing external_id: %+v", g)
		}
	}
}

func TestSSORejections(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	e.configureSSO(t, idp, map[string]any{"jit": false})
	c := e.ssoClient(t)
	resp := c.req("GET", "/sso/ws-a/login", nil, "")
	resp.Body.Close()
	resp = c.req("GET", "/sso/callback?code=1&state=wrong-state", nil, "")
	expectLoginError(t, resp)

	c = e.ssoClient(t)
	resp = e.followSSOLogin(t, c, "ws-a")
	expectLoginError(t, resp)

	idp.emailVer = ptrBool(false)
	idp.email = "bad@t.test"
	c = e.ssoClient(t)
	resp = e.followSSOLogin(t, c, "ws-a")
	expectLoginError(t, resp)

	idp.emailVer = ptrBool(true)
	idp.email = ""
	idp.upn = "upn@t.test"
	c = e.ssoClient(t)
	resp = e.followSSOLogin(t, c, "ws-a")
	if resp.StatusCode != 302 {
		t.Fatalf("upn fallback: %d", resp.StatusCode)
	}
	resp.Body.Close()

	must(t, e.svc.SetUserStatus(ctx, e.users["member"].ID, "suspended"))
	idp.email = "member@t.test"
	idp.upn = ""
	c = e.ssoClient(t)
	resp = e.followSSOLogin(t, c, "ws-a")
	expectLoginError(t, resp)
}

func TestSSOStateCookieAndRequireSSO(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	e.configureSSO(t, idp, map[string]any{"require_sso": true, "jit": true})
	idp.email = "member@t.test"
	if st := e.anon().do("POST", "/api/v1/auth/login", map[string]string{"email": "member@t.test", "password": pw}, nil); st != 403 {
		t.Fatalf("require_sso password: %d", st)
	}

	c := e.ssoClient(t)
	resp := c.req("GET", "/sso/ws-a/login", nil, "")
	var rawCK *http.Cookie
	for _, line := range resp.Header["Set-Cookie"] {
		if ck, err := http.ParseSetCookie(line); err == nil && ck.Name == "flutics_sso" {
			rawCK = ck
			break
		}
	}
	resp.Body.Close()
	if rawCK == nil {
		t.Fatal("no sso cookie")
	}
	parts := strings.SplitN(rawCK.Value, ".", 2)
	tampered := parts[0] + ".badsig"
	jar, _ := cookiejar.New(nil)
	c2 := &client{e: e, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin: e.srv.URL}
	u, _ := url.Parse(e.srv.URL)
	c2.hc.Jar.SetCookies(u, []*http.Cookie{{Name: "flutics_sso", Value: tampered, Path: "/sso"}})
	resp = c2.req("GET", "/sso/callback?code=1&state=nope", nil, "")
	expectLoginError(t, resp)

	st := ssoState{WS: "ws-a", State: "s", Nonce: "n", Verifier: oauth2.GenerateVerifier(), Exp: time.Now().Add(-time.Minute).Unix()}
	b, _ := marshalSSOState(st)
	srv := New(e.svc)
	val := base64.RawURLEncoding.EncodeToString(b) + "." + srv.sign(b)
	jar2, _ := cookiejar.New(nil)
	c3 := &client{e: e, hc: &http.Client{Jar: jar2, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin: e.srv.URL}
	c3.hc.Jar.SetCookies(u, []*http.Cookie{{Name: "flutics_sso", Value: val, Path: "/sso"}})
	resp = c3.req("GET", "/sso/callback?code=1&state=s", nil, "")
	expectLoginError(t, resp)
}

func TestSSOGroupMembershipChanges(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	idp.email = "member@t.test"
	e.configureSSO(t, idp, map[string]any{"jit": false})
	cfg, err := e.svc.GetIdP(ctx, e.wsA.ID, false)
	must(t, err)
	if cfg.GroupsClaim != "groups" {
		t.Fatalf("groups_claim: %q", cfg.GroupsClaim)
	}
	idp.groups = []string{"A"}
	c := e.ssoClient(t)
	resp := e.followSSOLogin(t, c, "ws-a")
	if !strings.Contains(resp.Header.Get("Location"), "/w/ws-a") {
		resp.Body.Close()
		t.Fatalf("redirect: %s", resp.Header.Get("Location"))
	}
	resp.Body.Close()
	if g := jwtClaimStrings(idp.lastIDToken, "groups"); len(g) != 1 || g[0] != "A" {
		t.Fatalf("jwt groups: %v emptyToken=%v", g, idp.lastIDToken == "")
	}
	if oidcMemberCount(t, e, e.users["member"].ID) != 1 {
		t.Fatal("expected one oidc group")
	}
	idp.groups = []string{"B"}
	c = e.ssoClient(t)
	resp = e.followSSOLogin(t, c, "ws-a")
	resp.Body.Close()
	if oidcMemberCount(t, e, e.users["member"].ID) != 1 {
		t.Fatal("expected swapped oidc group")
	}
}

func TestSSONonceMismatch(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	idp.email = "member@t.test"
	idp.forceNonce = "not-the-request-nonce"
	e.configureSSO(t, idp, map[string]any{"jit": false})
	c := e.ssoClient(t)
	resp := e.followSSOLogin(t, c, "ws-a")
	expectLoginError(t, resp)
}

func expectLoginError(t *testing.T, resp *http.Response) {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "/login?error=") {
		t.Fatalf("want login error redirect, got %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func oidcMemberCount(t *testing.T, e *env, uid string) int {
	t.Helper()
	n := 0
	gs, _ := e.svc.ListGroups(ctx, e.wsA.ID)
	for _, g := range gs {
		if g.Source != "oidc" {
			continue
		}
		for _, m := range g.Members {
			if m.ID == uid {
				n++
			}
		}
	}
	return n
}

func ptrBool(b bool) *bool { return &b }
