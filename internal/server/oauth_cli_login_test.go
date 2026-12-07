package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	fluticsclient "github.com/flutics/flutics/internal/client"
)

func TestOAuthCLIAuthorizeScopesNotInvalidScope(t *testing.T) {
	e := setup(t)
	cid := registerTestClient(t, e)
	scope := fluticsclient.CLIOAuthScopeParam()
	ch := pkceChallenge(testPKCEVerifier)
	resp := e.anon().req("GET", "/oauth/authorize?"+url.Values{
		"response_type":         {"code"},
		"client_id":             {cid},
		"redirect_uri":          {"http://localhost:9999/cb"},
		"code_challenge":        {ch},
		"code_challenge_method": {"S256"},
		"scope":                 {scope},
	}.Encode(), nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	if strings.Contains(loc, "error=invalid_scope") {
		t.Fatalf("CLI scopes rejected: %s", loc)
	}
	if !strings.Contains(loc, "/login?") {
		t.Fatalf("expected login redirect, got %s", loc)
	}
}

func TestOAuthCLILoginScopeRoundTripOnOrgHost(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)
	cid := registerTestClientOnHost(t, e, hostA)
	scope := fluticsclient.CLIOAuthScopeParam()
	verifier := testPKCEVerifier
	challenge := pkceChallenge(verifier)
	redirectURI := "http://localhost:9999/cb"
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {cid},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"scope":                 {scope},
		"resource":              {"http://" + hostA + "/mcp"},
	}
	e.host = hostA
	owner := e.login("a-admin@test")
	var redir map[string]string
	if st := owner.do("POST", "/api/v1/oauth/consent?"+q.Encode(), map[string]any{"action": "allow"}, &redir); st != 200 {
		t.Fatalf("consent: %d", st)
	}
	u, err := url.Parse(redir["redirect"])
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("iss") != "http://"+hostA {
		t.Fatalf("iss=%q", u.Query().Get("iss"))
	}
	code := u.Query().Get("code")
	if code == "" {
		t.Fatal("missing code")
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {cid},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
		"resource":      {q.Get("resource")},
	}
	req := httptest.NewRequest(http.MethodPost, e.srv.URL+"/oauth/token", strings.NewReader(form.Encode()))
	req.Host = hostA
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	e.server.Handler().ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("token: %d %s", rr.Code, rr.Body.String())
	}
	var tok map[string]any
	if err := json.NewDecoder(rr.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	if tok["access_token"] == "" || tok["refresh_token"] == "" {
		t.Fatalf("token response: %v", tok)
	}
}
