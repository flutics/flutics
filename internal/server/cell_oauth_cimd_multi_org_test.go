package server

import (
	"bytes"
	"context"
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

func chatgptCIMDPlatformDoc(t *testing.T) (docURL, redirectURI string, raw []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "core", "testdata", "chatgpt_cimd_client.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	json.Unmarshal(b, &meta)
	return meta["client_id"].(string), meta["redirect_uris"].([]any)[0].(string), b
}

func cimdOAuthTokenRoundTrip(t *testing.T, e *env, host, userEmail, docURL, redirectURI string, raw []byte) string {
	t.Helper()
	e.svc.OAuthCIMDFetch = func(_ context.Context, u string) (*core.OAuthCIMDMetadata, error) {
		if u != docURL {
			t.Fatalf("fetch url=%q", u)
		}
		var m core.OAuthCIMDMetadata
		json.Unmarshal(raw, &m)
		return &m, nil
	}
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {docURL}, "redirect_uri": {redirectURI},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {"apps:read"},
	}
	hc, csrf := cellLogin(t, e, host, userEmail)
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("authorize %s@%s: %d %s", userEmail, host, resp.StatusCode, b)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "/oauth/consent") {
		t.Fatalf("want consent, got %q", loc)
	}
	u, _ := url.Parse(loc)
	var redir map[string]string
	st := cellPostJSON(t, hc, e, host, "/api/v1/oauth/consent?"+u.RawQuery, csrf, map[string]any{"action": "allow"}, &redir)
	if st != 200 {
		t.Fatalf("consent: %d", st)
	}
	cb, _ := url.Parse(redir["redirect"])
	code := cb.Query().Get("code")
	tokForm := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {docURL}, "code": {code},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier},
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
	return tok["access_token"].(string)
}

func TestCellOAuthCIMDTwoOrgsSameURL(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	docURL, redirectURI, raw := chatgptCIMDPlatformDoc(t)

	tokA := cimdOAuthTokenRoundTrip(t, e, hostA, "a-admin@test", docURL, redirectURI, raw)
	tokB := cimdOAuthTokenRoundTrip(t, e, hostB, "b-admin@test", docURL, redirectURI, raw)
	if tokA == tokB {
		t.Fatal("tokens should differ")
	}

	// The test pool scopes each connection to the context org, so count per org.
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	for _, oid := range []org.ID{org.DefaultID, orgB} {
		var count int
		octx := org.WithContext(context.Background(), oid)
		if err := e.svc.DB.QueryRow(octx, `select count(*) from flutics.oauth_clients where id = $1`, docURL).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("org %s: want 1 oauth_clients row for the CIMD url, got %d", oid, count)
		}
	}

	ctxA := org.WithContext(context.Background(), org.DefaultID)
	grantsA, err := e.svc.ListOAuthGrants(ctxA, e.users["a"].ID)
	must(t, err)
	orgBID, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	ctxB := org.WithContext(context.Background(), orgBID)
	grantsB, err := e.svc.ListOAuthGrants(ctxB, e.users["b"].ID)
	must(t, err)
	if len(grantsA) != 1 || len(grantsB) != 1 || grantsA[0].ClientID != docURL {
		t.Fatalf("grants A=%d B=%d", len(grantsA), len(grantsB))
	}
	if grantsA[0].ID == grantsB[0].ID {
		t.Fatal("grant ids must differ per org")
	}

	mcpBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	mcpA, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/mcp", bytes.NewReader([]byte(mcpBody)))
	mcpA.Host = hostA
	mcpA.Header.Set("Authorization", "Bearer "+tokA)
	mcpA.Header.Set("Content-Type", "application/json")
	mcpA.Header.Set("Accept", "application/json, text/event-stream")
	mcpA.Header.Set("X-Forwarded-Proto", "https")
	rA, err := http.DefaultClient.Do(mcpA)
	must(t, err)
	rA.Body.Close()
	if rA.StatusCode != 200 {
		t.Fatalf("mcp orgA: %d", rA.StatusCode)
	}
	mcpB, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/mcp", bytes.NewReader([]byte(mcpBody)))
	mcpB.Host = hostB
	mcpB.Header.Set("Authorization", "Bearer "+tokB)
	mcpB.Header.Set("Content-Type", "application/json")
	mcpB.Header.Set("Accept", "application/json, text/event-stream")
	mcpB.Header.Set("X-Forwarded-Proto", "https")
	rB, err := http.DefaultClient.Do(mcpB)
	must(t, err)
	rB.Body.Close()
	if rB.StatusCode != 200 {
		t.Fatalf("mcp orgB: %d", rB.StatusCode)
	}
}

func TestCellOAuthCIMDDisablePerOrg(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	docURL, redirectURI, raw := chatgptCIMDPlatformDoc(t)

	_ = cimdOAuthTokenRoundTrip(t, e, hostB, "b-admin@test", docURL, redirectURI, raw)
	_ = cimdOAuthTokenRoundTrip(t, e, hostA, "a-admin@test", docURL, redirectURI, raw)

	ctxA := org.WithContext(context.Background(), org.DefaultID)
	if err := e.svc.SetOAuthClientDisabled(ctxA, docURL, true, e.users["a"].ID); err != nil {
		t.Fatal(err)
	}
	core.InvalidateOAuthCIMDCache(ctxA, docURL)

	challenge := pkceChallenge(testPKCEVerifier)
	authQS := url.Values{
		"response_type": {"code"}, "client_id": {docURL}, "redirect_uri": {redirectURI},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req.Host = hostA
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("orgA disabled: want 400 got %d", rr.Code)
	}

	orgBID, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	ctxB := org.WithContext(context.Background(), orgBID)
	core.InvalidateOAuthCIMDCache(ctxB, docURL)
	hc, csrf := cellLogin(t, e, hostB, "b-admin@test")
	req2, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+authQS.Encode(), nil)
	req2.Host = hostB
	req2.Header.Set("X-Forwarded-Proto", "https")
	resp2, err := hc.Do(req2)
	must(t, err)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusFound {
		t.Fatalf("orgB should authorize: %d", resp2.StatusCode)
	}
	loc := resp2.Header.Get("Location")
	u, _ := url.Parse(loc)
	var redir map[string]string
	st := cellPostJSON(t, hc, e, hostB, "/api/v1/oauth/consent?"+u.RawQuery, csrf, map[string]any{"action": "allow"}, &redir)
	if st != 200 || !strings.Contains(redir["redirect"], "code=") {
		t.Fatalf("orgB consent: %d %v", st, redir)
	}
}
