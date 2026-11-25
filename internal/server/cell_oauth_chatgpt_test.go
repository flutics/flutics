package server

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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

func TestCellOAuthCIMDAuthorize(t *testing.T) {
	e, slug, _ := setupCellTwoOrgs(t)
	host := cellHost(slug, e.svc.Cfg.Cell.BaseDomain)

	sys := org.WithSystem(e.t.Context())
	must(e.t, e.svc.ReplaceAllowlist(sys, "egress", "instance", "", "", e.users["a"].ID, []string{"127.0.0.1"}))

	var docURL string
	metaSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id":                  docURL,
			"client_name":                "OpenAI",
			"redirect_uris":              []string{"https://chatgpt.com/aip/oauth/callback"},
			"token_endpoint_auth_method": "none",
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
