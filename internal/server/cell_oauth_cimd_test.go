package server

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/org"
)

func cellOAuthGET(t *testing.T, e *env, host, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+path, nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Proto", "https")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", host, path, rr.Code, rr.Body.String())
	}
	var out map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCellOAuthAuthorizationServerMetadataExact(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	e.svc.Cfg.PublicURL = "http://localhost:8080"
	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)

	expect := func(host, slug string) {
		t.Helper()
		meta := cellOAuthGET(t, e, host, "/.well-known/oauth-authorization-server")
		wantBase := "https://" + host
		if meta["issuer"] != wantBase {
			t.Fatalf("issuer=%v want %s", meta["issuer"], wantBase)
		}
		if meta["authorization_endpoint"] != wantBase+"/oauth/authorize" {
			t.Fatalf("authorization_endpoint=%v", meta["authorization_endpoint"])
		}
		if meta["token_endpoint"] != wantBase+"/oauth/token" {
			t.Fatalf("token_endpoint=%v", meta["token_endpoint"])
		}
		if meta["registration_endpoint"] != wantBase+"/oauth/register" {
			t.Fatalf("registration_endpoint=%v", meta["registration_endpoint"])
		}
		if meta["client_id_metadata_document_supported"] != true {
			t.Fatalf("CIMD flag missing: %v", meta["client_id_metadata_document_supported"])
		}
		if meta["authorization_response_iss_parameter_supported"] != true {
			t.Fatalf("iss flag missing: %v", meta["authorization_response_iss_parameter_supported"])
		}
		if strings.Contains(meta["token_endpoint"].(string), "localhost") {
			t.Fatalf("metadata leaked localhost")
		}
		_ = slug
	}
	expect(hostA, slugA)
	expect(hostB, slugB)
}

func TestOAuthCIMDClientAuthorize(t *testing.T) {
	e := setup(t)
	sys := org.WithSystem(context.Background())
	must(t, e.svc.ReplaceAllowlist(sys, "egress", "instance", "", "", e.users["owner"].ID, []string{"127.0.0.1"}))

	redirectURI := "http://localhost:9999/cb"
	var docURL string
	metaSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth-client.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"client_id": docURL, "client_name": "Chat client",
			"redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "none",
			"grant_types": []string{"authorization_code"},
		})
	}))
	metaSrv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	metaSrv.StartTLS()
	t.Cleanup(metaSrv.Close)
	docURL = metaSrv.URL + "/oauth-client.json"

	challenge := pkceChallenge(testPKCEVerifier)
	authQS := "response_type=code&client_id=" + url.QueryEscape(docURL) +
		"&redirect_uri=" + url.QueryEscape(redirectURI) +
		"&code_challenge=" + challenge + "&code_challenge_method=S256&scope=apps%3Aread"

	owner := e.login("owner")
	resp := owner.req("GET", "/oauth/authorize?"+authQS, nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("authorize: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "/oauth/consent") {
		t.Fatalf("want consent, got %s", loc)
	}
}
