package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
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
)

func TestCellOAuthChatGPTDCRAndAuthorize(t *testing.T) {
	e, slug, _ := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	host := cellHost(slug, base)
	e.svc.Cfg.Cell.CPIssuer = "https://login.flutics.com"

	get := func(path string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, e.srv.URL+path, nil)
		req.Host = host
		req.Header.Set("X-Forwarded-Proto", "https")
		rr := httptest.NewRecorder()
		e.server.Handler().ServeHTTP(rr, req)
		var out map[string]any
		_ = json.NewDecoder(rr.Body).Decode(&out)
		return rr.Code, out
	}

	st, asMeta := get("/.well-known/oauth-authorization-server")
	if st != 200 {
		t.Fatalf("as metadata: %d", st)
	}
	regURL, _ := asMeta["registration_endpoint"].(string)
	if !strings.Contains(regURL, slug+".") {
		t.Fatalf("registration_endpoint=%q", regURL)
	}
	st, prMeta := get("/.well-known/oauth-protected-resource/mcp")
	if st != 200 {
		t.Fatalf("protected resource: %d", st)
	}
	resource, _ := prMeta["resource"].(string)
	if !strings.Contains(resource, "/mcp") {
		t.Fatalf("resource=%q", resource)
	}

	var clientID string
	req := httptest.NewRequest(http.MethodPost, e.srv.URL+"/oauth/register", bytes.NewReader([]byte(`{"client_name":"ChatGPT","redirect_uris":["https://chatgpt.com/aip/oauth/callback"],"token_endpoint_auth_method":"none"}`)))
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != 201 {
		t.Fatalf("dcr: %d %s", rr.Code, rr.Body.String())
	}
	var reg map[string]any
	json.NewDecoder(rr.Body).Decode(&reg)
	clientID, _ = reg["client_id"].(string)
	if clientID == "" {
		t.Fatal("no client_id")
	}

	challenge := pkceChallenge(testPKCEVerifier)
	authQS := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {"https://chatgpt.com/aip/oauth/callback"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"resource":              {resource},
	}
	req = httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	rr = httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code == 400 {
		b, _ := io.ReadAll(rr.Body)
		if strings.Contains(string(b), "unknown client") {
			t.Fatalf("authorize unknown client after dcr: %s", b)
		}
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("authorize status=%d body=%s", rr.Code, rr.Body.String())
	}
	loc := rr.Header().Get("Location")
	if !strings.Contains(loc, "login.flutics.com") && !strings.Contains(loc, "/oauth/consent") && !strings.Contains(loc, "/login") {
		t.Fatalf("unexpected redirect %q", loc)
	}
}

func chatgptCIMDFixture(t *testing.T, filename string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "core", "testdata", filename))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCellOAuthChatGPTCIMDPlatformAuthorize(t *testing.T) {
	e, slug, _ := setupCellTwoOrgs(t)
	host := cellHost(slug, e.svc.Cfg.Cell.BaseDomain)
	raw := chatgptCIMDFixture(t, "chatgpt_cimd_client.json")
	var meta map[string]any
	json.Unmarshal(raw, &meta)
	docURL := meta["client_id"].(string)
	redirectURI := meta["redirect_uris"].([]any)[0].(string)
	e.svc.OAuthCIMDFetch = func(_ context.Context, u string) (*core.OAuthCIMDMetadata, error) {
		if u != docURL {
			t.Fatalf("url=%q", u)
		}
		var m core.OAuthCIMDMetadata
		json.Unmarshal(raw, &m)
		return &m, nil
	}
	prMeta := cellOAuthGET(t, e, host, "/.well-known/oauth-protected-resource/mcp")
	resource, _ := prMeta["resource"].(string)
	challenge := pkceChallenge(testPKCEVerifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {docURL}, "redirect_uri": {redirectURI},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "resource": {resource},
	}
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code == 400 {
		t.Fatalf("unknown client: %s", rr.Body.String())
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "auth_method") {
		t.Fatalf("response leaked reason: %s", rr.Body.String())
	}
}

func TestCellOAuthChatGPTCIMDCallbackAuthorize(t *testing.T) {
	e, slug, _ := setupCellTwoOrgs(t)
	host := cellHost(slug, e.svc.Cfg.Cell.BaseDomain)
	raw := chatgptCIMDFixture(t, "chatgpt_cimd_callback_client.json")
	var meta map[string]any
	json.Unmarshal(raw, &meta)
	docURL := meta["client_id"].(string)
	redirectURI := meta["redirect_uris"].([]any)[0].(string)
	e.svc.OAuthCIMDFetch = func(_ context.Context, u string) (*core.OAuthCIMDMetadata, error) {
		var m core.OAuthCIMDMetadata
		json.Unmarshal(raw, &m)
		if u != docURL {
			t.Fatalf("url=%q", u)
		}
		return &m, nil
	}
	challenge := pkceChallenge(testPKCEVerifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {docURL}, "redirect_uri": {redirectURI},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code == 400 && strings.Contains(rr.Body.String(), "unknown client") {
		t.Fatalf("%s", rr.Body.String())
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("status=%d", rr.Code)
	}
}

func TestCellOAuthCIMDAuthorize(t *testing.T) {
	e, slug, _ := setupCellTwoOrgs(t)
	host := cellHost(slug, e.svc.Cfg.Cell.BaseDomain)

	sys := org.WithSystem(e.t.Context())
	must(e.t, e.svc.ReplaceAllowlist(sys, "egress", "instance", "", "", e.users["a"].ID, []string{"127.0.0.1"}))

	var docURL string
	metaSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": docURL, "client_name": "OpenAI",
			"redirect_uris":              []string{"https://chatgpt.com/aip/oauth/callback"},
			"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code"},
		})
	}))
	metaSrv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	metaSrv.StartTLS()
	t.Cleanup(metaSrv.Close)
	docURL = metaSrv.URL + "/openai/oauth/client.json"

	prMeta := cellOAuthGET(t, e, host, "/.well-known/oauth-protected-resource/mcp")
	resource, _ := prMeta["resource"].(string)
	challenge := pkceChallenge(testPKCEVerifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {docURL},
		"redirect_uri":   {"https://chatgpt.com/aip/oauth/callback"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"resource": {resource},
	}
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code == 400 && strings.Contains(rr.Body.String(), "unknown client") {
		t.Fatalf("cimd authorize: %s", rr.Body.String())
	}
	if rr.Code != http.StatusFound {
		t.Fatalf("cimd authorize status=%d", rr.Code)
	}
}

func TestCellOAuthDCRWrongOrgRejected(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	clientOnB := registerTestClientOnHost(t, e, hostB)

	challenge := pkceChallenge(testPKCEVerifier)
	prMeta := cellOAuthGET(t, e, hostA, "/.well-known/oauth-protected-resource/mcp")
	resource, _ := prMeta["resource"].(string)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {clientOnB},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_challenge": {challenge},
		"code_challenge_method": {"S256"}, "resource": {resource},
	}
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = hostA
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status=%d %s", rr.Code, rr.Body.String())
	}
	var body map[string]any
	_ = json.NewDecoder(rr.Body).Decode(&body)
	errObj, _ := body["error"].(map[string]any)
	msg, _ := errObj["message"].(string)
	if !strings.Contains(msg, "unknown client") || !strings.Contains(msg, "/oauth/register") {
		t.Fatalf("message=%q", msg)
	}
}

func TestCellOAuthRemoteMCPE2E(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	host := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)

	mcpReq := httptest.NewRequest(http.MethodPost, e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	mcpReq.Host = host
	mcpReq.Header.Set("Content-Type", "application/json")
	mcpReq.Header.Set("Accept", "application/json, text/event-stream")
	mcpReq.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, mcpReq)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("mcp unauth: %d", rr.Code)
	}
	www := rr.Header().Get("WWW-Authenticate")
	if !strings.Contains(www, "resource_metadata=") {
		t.Fatalf("WWW-Authenticate=%q", www)
	}

	prMeta := cellOAuthGET(t, e, host, "/.well-known/oauth-protected-resource/mcp")
	resource, _ := prMeta["resource"].(string)
	if !strings.Contains(resource, slugA+".") || !strings.HasSuffix(resource, "/mcp") {
		t.Fatalf("resource=%q", resource)
	}
	asMeta := cellOAuthGET(t, e, host, "/.well-known/oauth-authorization-server")
	if asMeta["client_id_metadata_document_supported"] != true {
		t.Fatal("missing CIMD support flag")
	}

	clientID := registerTestClientOnHost(t, e, host)
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {clientID},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_challenge": {challenge},
		"code_challenge_method": {"S256"}, "resource": {resource}, "scope": {"apps:read"},
	}
	hc, csrf := cellLogin(t, e, host, "a-admin@test")
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("authorize: %d %s", resp.StatusCode, b)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "/oauth/consent") {
		t.Fatalf("want consent, got %q", loc)
	}
	u, _ := url.Parse(loc)
	var redir map[string]string
	st := cellPostJSON(t, hc, e, host, "/api/v1/oauth/consent?"+u.RawQuery, csrf, map[string]any{"action": "allow"}, &redir)
	if st != 200 || !strings.Contains(redir["redirect"], "code=") {
		t.Fatalf("consent: %d %v", st, redir)
	}
	cb, _ := url.Parse(redir["redirect"])
	code := cb.Query().Get("code")

	tokForm := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {verifier}, "resource": {resource},
	}
	tokReq, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/oauth/token", strings.NewReader(tokForm.Encode()))
	tokReq.Host = host
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokReq.Header.Set("X-Forwarded-Proto", "https")
	tokResp, err := http.DefaultClient.Do(tokReq)
	must(t, err)
	defer tokResp.Body.Close()
	var tok map[string]any
	json.NewDecoder(tokResp.Body).Decode(&tok)
	if tokResp.StatusCode != 200 || tok["access_token"] == "" {
		t.Fatalf("token: %d %v", tokResp.StatusCode, tok)
	}
	access := tok["access_token"].(string)

	mcp2, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	mcp2.Host = host
	mcp2.Header.Set("Authorization", "Bearer "+access)
	mcp2.Header.Set("Content-Type", "application/json")
	mcp2.Header.Set("Accept", "application/json, text/event-stream")
	mcp2.Header.Set("X-Forwarded-Proto", "https")
	mcpResp, err := http.DefaultClient.Do(mcp2)
	must(t, err)
	defer mcpResp.Body.Close()
	if mcpResp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(mcpResp.Body)
		t.Fatalf("mcp authed: %d %s", mcpResp.StatusCode, b)
	}
}
