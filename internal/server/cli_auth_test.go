package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
)

func createCLIAuthCode(t *testing.T, e *env) (string, string) {
	t.Helper()
	owner := e.login("owner")
	verifier := testPKCEVerifier
	state := strings.Repeat("s", 32) // long enough for the 20-256 length check
	redirectURI := "http://127.0.0.1:54321/callback"
	challenge := pkceChallenge(verifier)
	approve := url.Values{
		"csrf":           {owner.csrf},
		"redirect_uri":   {redirectURI},
		"state":          {state},
		"code_challenge": {challenge},
	}
	resp := owner.req("POST", "/cli/authorize", strings.NewReader(approve.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	if resp.StatusCode != 302 {
		t.Fatalf("approve: %d", resp.StatusCode)
	}
	redirect, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if redirect.Query().Get("state") != state {
		t.Fatalf("state mismatch in redirect: %s", redirect)
	}
	return redirect.Query().Get("code"), verifier
}

func exchangeCLIAuthCode(t *testing.T, e *env, code, verifier string) (int, map[string]any) {
	t.Helper()
	var out map[string]any
	status := e.anon().do("POST", "/api/v1/auth/cli/exchange", map[string]string{"code": code, "verifier": verifier}, &out)
	return status, out
}

func TestCLIAuthExchangeSuccessAndSingleUse(t *testing.T) {
	e := setup(t)
	must(t, e.svc.AddMember(ctx, e.wsB.ID, e.users["owner"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", e.users["owner"].ID, []string{e.svc.BuiltinRoleID(ctx, "Member")}))
	code, verifier := createCLIAuthCode(t, e)
	status, out := exchangeCLIAuthCode(t, e, code, verifier)
	if status != 200 || out["token"] == "" {
		t.Fatalf("exchange failed or returned no token (HTTP %d)", status)
	}
	raw := out["token"].(string)
	token, err := e.svc.APITokenByRaw(ctx, raw)
	must(t, err)
	if token.WorkspaceID != nil {
		t.Fatalf("CLI token should not be workspace-bound: %+v", token.WorkspaceID)
	}
	client := e.anon()
	client.bearer = raw
	resp := client.req("GET", "/api/v1/workspaces", nil, "")
	defer resp.Body.Close()
	var workspaces []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&workspaces); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || len(workspaces) != 2 {
		t.Fatalf("list workspaces: %d %v", resp.StatusCode, workspaces)
	}
	slugs := map[string]bool{workspaces[0]["slug"].(string): true, workspaces[1]["slug"].(string): true}
	if !slugs["ws-a"] || !slugs["ws-b"] {
		t.Fatalf("workspaces missing: %v", slugs)
	}
	if status, out := exchangeCLIAuthCode(t, e, code, verifier); status == 200 {
		t.Fatalf("code reuse succeeded: %v", out)
	}
}

func TestCLIAuthExchangeRejectsWrongVerifier(t *testing.T) {
	e := setup(t)
	code, _ := createCLIAuthCode(t, e)
	// A well-formed but different verifier: same length as a real one, so the
	// test exercises the PKCE comparison rather than input validation.
	wrongVerifier := strings.Repeat("b", len(testPKCEVerifier))
	if status, _ := exchangeCLIAuthCode(t, e, code, wrongVerifier); status == 200 {
		t.Fatal("wrong verifier was accepted")
	}
	if status, _ := exchangeCLIAuthCode(t, e, code, testPKCEVerifier); status == 200 {
		t.Fatal("code was reusable after a failed exchange")
	}
}

func TestCLIAuthExchangeRejectsExpiredCode(t *testing.T) {
	e := setup(t)
	code, verifier := createCLIAuthCode(t, e)
	_, err := e.svc.DB.Exec(ctx, `update flutics.cli_authorization_codes set expires_at = $2 where code_hash = $1`, auth.HashToken(code), time.Now().Add(-time.Second))
	must(t, err)
	if status, _ := exchangeCLIAuthCode(t, e, code, verifier); status == 200 {
		t.Fatal("expired code was accepted")
	}
}

// form-action is enforced across the redirect chain of a form submission, so a
// CSP of `form-action 'self'` blocks the 302 to the loopback callback and the
// CLI login silently fails in the browser. The page must allow that origin.
func TestCLIAuthorizeUnauthenticatedStartRedirects(t *testing.T) {
	e := setup(t)
	redirectURI := "http://127.0.0.1:54321/callback"
	path := "/cli/authorize?redirect_uri=" + url.QueryEscape(redirectURI) +
		"&state=" + strings.Repeat("s", 32) +
		"&code_challenge=" + pkceChallenge(testPKCEVerifier)
	resp := e.anon().req("GET", path, nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize start: want 302, got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "/login") {
		t.Fatalf("want login redirect, got %q", loc)
	}
	if !strings.Contains(loc, "next=") {
		t.Fatalf("want return path in next=, got %q", loc)
	}
}

func TestCLIAuthorizeApproveRequiresSession(t *testing.T) {
	e := setup(t)
	redirectURI := "http://127.0.0.1:54321/callback"
	approve := url.Values{
		"csrf":           {"nope"},
		"redirect_uri":   {redirectURI},
		"state":          {strings.Repeat("s", 32)},
		"code_challenge": {pkceChallenge(testPKCEVerifier)},
	}
	resp := e.anon().req("POST", "/cli/authorize", strings.NewReader(approve.Encode()), "application/x-www-form-urlencoded")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous approve: want 401, got %d", resp.StatusCode)
	}
}

func TestCLIAuthorizePageAllowsLoopbackFormAction(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	redirectURI := "http://127.0.0.1:54321/callback"
	path := "/cli/authorize?redirect_uri=" + url.QueryEscape(redirectURI) +
		"&state=" + strings.Repeat("s", 32) +
		"&code_challenge=" + pkceChallenge(testPKCEVerifier)
	resp := owner.req("GET", path, nil, "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authorize page: want 200, got %d", resp.StatusCode)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "form-action 'self' http://127.0.0.1:54321") {
		t.Fatalf("CSP must allow the loopback callback in form-action, got %q", csp)
	}
}
