package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCellOAuthMetadataPerOrg(t *testing.T) {
	e, slugA, slugB := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	e.svc.Cfg.PublicURL = "https://cell-internal.example" // must not appear in metadata

	fetch := func(host string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/.well-known/oauth-protected-resource/mcp", nil)
		req.Host = host
		rr := httptest.NewRecorder()
		e.server.Handler().ServeHTTP(rr, req)
		if rr.Code != 200 {
			t.Fatalf("%s: %d", host, rr.Code)
		}
		var out map[string]any
		if err := json.NewDecoder(rr.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	hostA := cellHost(slugA, base)
	hostB := cellHost(slugB, base)
	a := fetch(hostA)
	b := fetch(hostB)
	resA, _ := a["resource"].(string)
	resB, _ := b["resource"].(string)
	if resA == resB {
		t.Fatalf("same resource URL: %q", resA)
	}
	if !strings.Contains(resA, slugA+".") || !strings.Contains(resB, slugB+".") {
		t.Fatalf("resource URLs %q %q", resA, resB)
	}
	if strings.Contains(resA, "cell-internal") || strings.Contains(resB, "cell-internal") {
		t.Fatal("metadata used cell-wide FLUTICS_PUBLIC_URL")
	}
	serversA, _ := a["authorization_servers"].([]any)
	if len(serversA) != 1 || !strings.Contains(serversA[0].(string), slugA+".") {
		t.Fatalf("authorization_servers: %v", a["authorization_servers"])
	}
}

func TestCellOAuthAuthorizeRedirectsCentralLogin(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	e.svc.Cfg.Cell.CPIssuer = "https://login.flutics.com"

	clientID := registerTestClientOnHost(t, e, hostA)
	challenge := pkceChallenge(testPKCEVerifier)
	q := "response_type=code&client_id=" + clientID +
		"&redirect_uri=http%3A%2F%2Flocalhost%3A9999%2Fcb&code_challenge=" + challenge +
		"&code_challenge_method=S256&scope=apps%3Aread"
	req := httptest.NewRequest(http.MethodGet, e.srv.URL+"/oauth/authorize?"+q, nil)
	req.Host = hostA
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		b, _ := io.ReadAll(rr.Body)
		t.Fatalf("status=%d body=%s", rr.Code, b)
	}
	loc := rr.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://login.flutics.com") {
		t.Fatalf("location=%q", loc)
	}
	if !strings.Contains(loc, "org="+slugA) || !strings.Contains(loc, "return=") {
		t.Fatalf("location=%q", loc)
	}
	if !strings.Contains(loc, "oauth%2Fauthorize") {
		t.Fatalf("return should include authorize URL, got %q", loc)
	}
}
