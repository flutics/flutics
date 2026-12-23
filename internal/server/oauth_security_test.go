package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const testPKCEVerifier = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG-_~."

func TestOpenIDConfigurationRemoved(t *testing.T) {
	e := setup(t)
	resp := e.anon().req("GET", "/.well-known/openid-configuration", nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("openid-configuration: %d", resp.StatusCode)
	}
}

func TestDCRRateLimit(t *testing.T) {
	e := setup(t)
	e.svc.Limiter.Disabled = false
	body := map[string]any{"client_name": "x", "redirect_uris": []string{"http://localhost:1/cb"}, "token_endpoint_auth_method": "none"}
	var last int
	for i := 0; i < 125; i++ {
		last = e.anon().do("POST", "/oauth/register", body, nil)
	}
	if last != 429 {
		t.Fatalf("expected 429 after burst, got %d", last)
	}
}

func TestInvalidScopeRedirect(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	cid := registerTestClient(t, e)
	ch := pkceChallenge(testPKCEVerifier)
	resp := owner.req("GET", "/oauth/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {cid}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {ch}, "code_challenge_method": {"S256"}, "scope": {"users:delete"},
	}.Encode(), nil, "")
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode != 302 || !strings.Contains(loc, "error=invalid_scope") {
		t.Fatalf("got %d %s", resp.StatusCode, loc)
	}
	if !strings.Contains(loc, "error_description=") {
		t.Fatalf("missing error_description: %s", loc)
	}
}

func TestOAuthTokenRejectedOnAPI(t *testing.T) {
	e := setup(t)
	tok := oauthAccessToken(t, e, e.login("owner"), registerTestClient(t, e))
	st := e.anon().do("GET", "/api/v1/me", nil, nil)
	_ = st
	c := e.anon()
	c.bearer = tok
	if st := c.do("GET", "/api/v1/me", nil, nil); st != 403 {
		t.Fatalf("oauth on API: %d", st)
	}
}

func TestOAuthConsentCSRFAndOrigin(t *testing.T) {
	e := setup(t)
	cid := registerTestClient(t, e)
	ch := pkceChallenge(testPKCEVerifier)
	qs := url.Values{
		"response_type": {"code"}, "client_id": {cid}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {ch}, "code_challenge_method": {"S256"},
	}.Encode()
	c := e.login("owner")
	c.csrf = ""
	if st := c.do("POST", "/api/v1/oauth/consent?"+qs, map[string]any{"action": "allow", "workspace_id": e.wsA.ID}, nil); st != 403 {
		t.Fatalf("no csrf: %d", st)
	}
	c2 := e.login("owner")
	c2.origin = "https://evil.example"
	if st := c2.do("POST", "/api/v1/oauth/consent?"+qs, map[string]any{"action": "allow", "workspace_id": e.wsA.ID}, nil); st != 403 {
		t.Fatalf("foreign origin: %d", st)
	}
}

func TestDCRDisabled(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	if st := admin.do("PUT", "/api/v1/admin/oauth/settings", map[string]any{"dcr_enabled": false}, nil); st != 200 {
		t.Fatalf("settings: %d", st)
	}
	if st := e.anon().do("POST", "/oauth/register", map[string]any{
		"client_name": "x", "redirect_uris": []string{"http://localhost:9/cb"}, "token_endpoint_auth_method": "none",
	}, nil); st != 403 {
		t.Fatalf("dcr disabled: %d", st)
	}
}

func TestAdminOAuthForbidden(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/admin/oauth/clients", nil, nil); st != 403 {
		t.Fatalf("member admin oauth: %d", st)
	}
}

func TestSuspendedUserOAuthFails(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	cid := registerTestClient(t, e)
	access := oauthAccessToken(t, e, member, cid)
	must(t, e.svc.SetUserStatus(ctx, e.users["member"].ID, "suspended"))
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	r.Header.Set("Authorization", "Bearer "+access)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	mcpResp, _ := http.DefaultClient.Do(r)
	mcpResp.Body.Close()
	if mcpResp.StatusCode != 401 {
		t.Fatalf("suspended mcp: %d", mcpResp.StatusCode)
	}
}

func TestDisabledClientTokenFails(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	cid := registerTestClient(t, e)
	access := oauthAccessToken(t, e, owner, cid)
	must(t, e.svc.SetOAuthClientDisabled(ctx, cid, true, e.users["owner"].ID))
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	r.Header.Set("Authorization", "Bearer "+access)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	resp, _ := http.DefaultClient.Do(r)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("disabled client: %d", resp.StatusCode)
	}
}

func TestPKCEPlainRejected(t *testing.T) {
	e := setup(t)
	cid := registerTestClient(t, e)
	resp := e.anon().req("GET", "/oauth/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {cid}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {"plainchallengevalue12345678901234567890123"}, "code_challenge_method": {"plain"},
	}.Encode(), nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("plain pkce: %d", resp.StatusCode)
	}
}

func TestRedirectURIMismatchAtToken(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	cid := registerTestClient(t, e)
	code := oauthAuthCode(t, e, owner, cid)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {cid}, "code": {code},
		"redirect_uri": {"http://localhost:1/cb"}, "code_verifier": {testPKCEVerifier}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != 400 || body["error"] != "invalid_grant" {
		t.Fatalf("token redirect mismatch: %d %v", resp.StatusCode, body)
	}
}

func TestNarrowedConsentEnforcedOnRefresh(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	cid := registerTestClient(t, e)
	_, refresh := oauthTokenPair(t, e, owner, cid, "apps:read apps:execute")
	grant, err := e.svc.GetOAuthGrant(ctx, e.users["owner"].ID, cid)
	must(t, err)
	e.svc.DB.Exec(ctx, `update flutics.oauth_grants set scopes = $2 where id = $1`, grant.ID, []string{"apps:read"})
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {cid}, "refresh_token": {refresh}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if tok["scope"] != "apps:read" {
		t.Fatalf("refresh scope: %v", tok["scope"])
	}
}

func oauthAccessToken(t *testing.T, e *env, c *client, cid string) string {
	access, _ := oauthTokenPair(t, e, c, cid, "apps:read apps:execute")
	return access
}

func oauthTokenPair(t *testing.T, e *env, c *client, cid, scope string) (string, string) {
	code := oauthAuthCode(t, e, c, cid, scope)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {cid}, "code": {code},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {testPKCEVerifier}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if tok["access_token"] == nil {
		t.Fatalf("token exchange failed: %d", resp.StatusCode)
	}
	return tok["access_token"].(string), tok["refresh_token"].(string)
}

func oauthAuthCode(t *testing.T, e *env, c *client, cid string, scope ...string) string {
	sc := "apps:read apps:execute"
	if len(scope) > 0 {
		sc = scope[0]
	}
	ch := pkceChallenge(testPKCEVerifier)
	qs := url.Values{"response_type": {"code"}, "client_id": {cid}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {ch}, "code_challenge_method": {"S256"}, "scope": {sc}}.Encode()
	var redir map[string]string
	if st := c.do("POST", "/api/v1/oauth/consent?"+qs, map[string]any{"action": "allow"}, &redir); st != 200 {
		t.Fatalf("consent: %d", st)
	}
	u, _ := url.Parse(redir["redirect"])
	return u.Query().Get("code")
}

func TestOAuthUnknownClientMessageNoOracle(t *testing.T) {
	doc := "https://clients.example.test/acme/oauth.json"
	for _, reason := range []string{
		"client disabled",
		"client metadata document returned HTTP 404",
		"client metadata document is not valid JSON",
	} {
		msg := oauthUnknownClientMessage(doc, reason)
		if strings.Contains(msg, "404") || strings.Contains(msg, "disabled") || strings.Contains(msg, "JSON") {
			t.Fatalf("leaked %q in %q", reason, msg)
		}
	}
	msg := oauthUnknownClientMessage("flt_dcr_abc", "not registered in this organization")
	if !strings.Contains(msg, "/oauth/register") {
		t.Fatalf("%q", msg)
	}
}

func TestExpiredAuthCode(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	cid := registerTestClient(t, e)
	code := oauthAuthCode(t, e, owner, cid)
	e.svc.DB.Exec(ctx, `update flutics.oauth_authorization_codes set expires_at = now() - interval '1 minute'`)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {cid}, "code": {code},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {testPKCEVerifier}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != 400 || body["error"] != "invalid_grant" {
		t.Fatalf("expired code: %d %v", resp.StatusCode, body)
	}
}
