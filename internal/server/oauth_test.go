package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestOAuthCIMDTokenRoundTrip(t *testing.T) {
	e := setup(t)
	raw := []byte(`{
		"client_id":"https://clients.example.test/oauth/client.json",
		"redirect_uris":["http://localhost:9999/cb"],
		"token_endpoint_auth_method":"private_key_jwt",
		"token_endpoint_auth_methods_supported":["none","private_key_jwt"],
		"grant_types":["authorization_code"],
		"client_name":"MCP Agent"
	}`)
	doc := "https://clients.example.test/oauth/client.json"
	e.svc.OAuthCIMDFetch = func(_ context.Context, u string) (*core.OAuthCIMDMetadata, error) {
		if u != doc {
			t.Fatalf("url=%q", u)
		}
		var m core.OAuthCIMDMetadata
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		return &m, nil
	}
	owner := e.login("owner")
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	authURL := "/oauth/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {doc}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"apps:read"},
	}.Encode()
	resp := owner.req("GET", authURL, nil, "")
	if resp.StatusCode != 302 {
		t.Fatalf("authorize: %d", resp.StatusCode)
	}
	resp.Body.Close()
	var redir map[string]string
	st := owner.do("POST", "/api/v1/oauth/consent?"+strings.Split(authURL, "?")[1], map[string]any{"action": "allow"}, &redir)
	if st != 200 {
		t.Fatalf("consent: %d", st)
	}
	u, _ := url.Parse(redir["redirect"])
	if u.Query().Get("iss") != strings.TrimRight(e.srv.URL, "/") {
		t.Fatalf("iss=%q", u.Query().Get("iss"))
	}
	code := u.Query().Get("code")
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {doc}, "code": {code},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {verifier}}
	resp = e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	if resp.StatusCode != 200 || tok["access_token"] == "" {
		t.Fatalf("token: %d %v", resp.StatusCode, tok)
	}
}

func TestOAuthDiscoveryAndDCR(t *testing.T) {
	e := setup(t)
	resp := e.anon().req("GET", "/.well-known/oauth-authorization-server", nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("metadata: %d", resp.StatusCode)
	}
	var meta map[string]any
	json.NewDecoder(resp.Body).Decode(&meta)
	if meta["registration_endpoint"] == "" || meta["token_endpoint"] == "" {
		t.Fatalf("missing endpoints: %v", meta)
	}
	resp2 := e.anon().req("GET", "/.well-known/oauth-protected-resource", nil, "")
	defer resp2.Body.Close()
	var pr map[string]any
	json.NewDecoder(resp2.Body).Decode(&pr)
	if pr["resource"] != e.srv.URL+"/mcp" {
		t.Fatalf("resource: %v", pr["resource"])
	}
	var reg map[string]any
	st := e.anon().do("POST", "/oauth/register", map[string]any{
		"client_name":                "Chat client",
		"redirect_uris":              []string{"http://localhost:9999/cb"},
		"token_endpoint_auth_method": "none",
	}, &reg)
	if st != 201 || reg["client_id"] == "" {
		t.Fatalf("dcr: %d %v", st, reg)
	}
}

func TestOAuthCodePKCEAndMCP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	clientID := registerTestClient(t, e)
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	authURL := "/oauth/authorize?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"http://localhost:9999/cb"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {"apps:read apps:execute"},
		"state":                 {"s1"},
	}.Encode()
	// Consent
	resp := owner.req("GET", authURL, nil, "")
	if resp.StatusCode != 302 {
		t.Fatalf("authorize: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "/oauth/consent") {
		t.Fatalf("want consent redirect, got %s", loc)
	}
	q, _ := url.Parse(loc)
	consentQS := q.RawQuery
	var redir map[string]string
	st := owner.do("POST", "/api/v1/oauth/consent?"+consentQS, map[string]any{"action": "allow", "workspace_id": e.wsA.ID}, &redir)
	if st != 200 || !strings.Contains(redir["redirect"], "code=") {
		t.Fatalf("consent: %d %v", st, redir)
	}
	u, _ := url.Parse(redir["redirect"])
	code := u.Query().Get("code")
	if code == "" {
		t.Fatal("no code")
	}
	var tok map[string]any
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {"http://localhost:9999/cb"},
		"code_verifier": {verifier},
	}
	resp = e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(&tok)
	if resp.StatusCode != 200 || tok["access_token"] == "" {
		t.Fatalf("token: %d %v", resp.StatusCode, tok)
	}
	access := tok["access_token"].(string)
	refresh := tok["refresh_token"].(string)

	// MCP tools/list with OAuth token
	mcpBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(mcpBody))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("Authorization", "Bearer "+access)
	mcpResp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer mcpResp.Body.Close()
	if mcpResp.StatusCode != 200 {
		b, _ := io.ReadAll(mcpResp.Body)
		t.Fatalf("mcp: %d %s", mcpResp.StatusCode, b)
	}

	// PAT still works
	var patOut struct{ Token string }
	st = owner.do("POST", "/api/v1/me/tokens", map[string]any{"name": "mcp", "workspace": "ws-a", "scopes": []string{"apps:read"}, "days": 1}, &patOut)
	if st != 201 {
		t.Fatalf("pat: %d", st)
	}
	r2, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(mcpBody))
	r2.Header.Set("Content-Type", "application/json")
	r2.Header.Set("Accept", "application/json, text/event-stream")
	r2.Header.Set("Authorization", "Bearer "+patOut.Token)
	mcpResp2, _ := http.DefaultClient.Do(r2)
	mcpResp2.Body.Close()
	if mcpResp2.StatusCode != 200 {
		t.Fatalf("pat mcp: %d", mcpResp2.StatusCode)
	}

	// Refresh rotation
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refresh)
	form.Del("code")
	form.Del("code_verifier")
	resp = e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	var tok2 map[string]any
	json.NewDecoder(resp.Body).Decode(&tok2)
	if resp.StatusCode != 200 || tok2["refresh_token"] == "" {
		t.Fatalf("refresh: %d %v", resp.StatusCode, tok2)
	}
	form.Set("refresh_token", refresh) // old refresh — reuse
	resp = e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	resp.Body.Close()
	if resp.StatusCode == 200 {
		t.Fatal("refresh reuse should fail")
	}

	// Revocation
	revForm := url.Values{"token": {access}, "client_id": {clientID}}
	resp = e.anon().req("POST", "/oauth/revoke", strings.NewReader(revForm.Encode()), "application/x-www-form-urlencoded")
	resp.Body.Close()
	r3, _ := http.NewRequest("POST", e.srv.URL+"/mcp", strings.NewReader(mcpBody))
	r3.Header.Set("Authorization", "Bearer "+access)
	r3.Header.Set("Content-Type", "application/json")
	r3.Header.Set("Accept", "application/json, text/event-stream")
	mcpResp3, err := http.DefaultClient.Do(r3)
	if err != nil {
		t.Fatal(err)
	}
	defer mcpResp3.Body.Close()
	if mcpResp3.StatusCode != 401 {
		t.Fatalf("revoked token: %d", mcpResp3.StatusCode)
	}
	if mcpResp3.Header.Get("WWW-Authenticate") == "" || !strings.Contains(mcpResp3.Header.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("www-authenticate: %q", mcpResp3.Header.Get("WWW-Authenticate"))
	}
}

func TestOAuthScopeRBACIntersection(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	clientID := registerTestClient(t, e)
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	authURL := "/oauth/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {"apps:read apps:create apps:update apps:execute"},
	}.Encode()
	viewer.req("GET", authURL, nil, "").Body.Close()
	var redir map[string]string
	viewer.do("POST", "/api/v1/oauth/consent?"+strings.Split(authURL, "?")[1], map[string]any{"action": "allow", "workspace_id": e.wsA.ID}, &redir)
	u, _ := url.Parse(redir["redirect"])
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {u.Query().Get("code")},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {verifier}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	access := tok["access_token"].(string)
	st := viewer.do("POST", "/api/v1/w/ws-a/apps/publish", map[string]any{"manifest": "x"}, nil)
	if st != 403 {
		t.Fatalf("viewer with broad oauth scopes still blocked by RBAC: %d", st)
	}
	_ = access
}

func TestMCPUnauthorizedWWWAuthenticate(t *testing.T) {
	e := setup(t)
	resp := e.anon().req("POST", "/mcp", strings.NewReader("{}"), "application/json")
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("status: %d", resp.StatusCode)
	}
	h := resp.Header.Get("WWW-Authenticate")
	if !strings.Contains(h, "resource_metadata") {
		t.Fatalf("header: %q", h)
	}
}

func registerTestClientOnHost(t *testing.T, e *env, host string) string {
	t.Helper()
	var reg map[string]any
	body, _ := json.Marshal(map[string]any{
		"client_name": "t", "redirect_uris": []string{"http://localhost:9999/cb"}, "token_endpoint_auth_method": "none",
	})
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/oauth/register", bytes.NewReader(body))
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("register: %d", resp.StatusCode)
	}
	json.NewDecoder(resp.Body).Decode(&reg)
	return reg["client_id"].(string)
}

func registerTestClient(t *testing.T, e *env) string {
	var reg map[string]any
	st := e.anon().do("POST", "/oauth/register", map[string]any{
		"client_name": "t", "redirect_uris": []string{"http://localhost:9999/cb"}, "token_endpoint_auth_method": "none",
	}, &reg)
	if st != 201 {
		t.Fatalf("register: %d", st)
	}
	return reg["client_id"].(string)
}

func TestNormalizeOAuthScopesDefault(t *testing.T) {
	sc, err := core.NormalizeOAuthScopes(nil)
	if err != nil || len(sc) != len(core.DefaultMCPOAuthScopes) {
		t.Fatalf("%v %v", sc, err)
	}
	if _, err := core.NormalizeOAuthScopes([]string{"users:delete"}); err == nil {
		t.Fatal("expected reject")
	}
}

func TestOAuthScopesCatalog(t *testing.T) {
	for _, s := range core.MCPOAuthScopes {
		if !rbac.Valid(s) && !core.ValidAgentScope(s) {
			t.Fatalf("bad scope %s", s)
		}
	}
}
