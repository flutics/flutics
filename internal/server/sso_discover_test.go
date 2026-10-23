package server

import (
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestAuthDiscoverByDomain(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	cfg := map[string]any{
		"issuer":            "https://login.example.com",
		"client_id":         "cid",
		"client_secret":     "secret",
		"enabled":           true,
		"jit":               true,
		"require_sso":       true,
		"sso_email_domains": []string{"sso-corp.test"},
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("put sso: %d", st)
	}
	var out map[string]any
	if st := e.anon().do("POST", "/api/v1/auth/discover", map[string]string{"email": "anyone@sso-corp.test"}, &out); st != 200 {
		t.Fatalf("discover sso: %d", st)
	}
	if out["method"] != "sso" || out["redirect"] != "/sso/ws-a/login" {
		t.Fatalf("sso discover: %v", out)
	}
	if out["require_password"] != false {
		t.Fatalf("require_password: %v", out["require_password"])
	}
	if st := e.anon().do("POST", "/api/v1/auth/discover", map[string]string{"email": "nobody@other.test"}, &out); st != 200 {
		t.Fatalf("discover password: %d", st)
	}
	if out["method"] != "password" {
		t.Fatalf("password discover: %v", out)
	}
	// Same domain, different local parts — same answer (no account enumeration).
	var a, b map[string]any
	e.anon().do("POST", "/api/v1/auth/discover", map[string]string{"email": "a@sso-corp.test"}, &a)
	e.anon().do("POST", "/api/v1/auth/discover", map[string]string{"email": "b@sso-corp.test"}, &b)
	if a["method"] != b["method"] || a["redirect"] != b["redirect"] {
		t.Fatalf("domain-only: %v vs %v", a, b)
	}
}

func TestSSOEmailDomainsRoundTrip(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	cfg := map[string]any{
		"issuer":            "https://login.example.com",
		"client_id":         "cid",
		"client_secret":     "secret",
		"enabled":           true,
		"sso_email_domains": []string{"one.sso.test", "two.sso.test"},
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("put sso: %d", st)
	}
	var got map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/sso", nil, &got); st != 200 {
		t.Fatalf("get sso: %d", st)
	}
	oidc, _ := got["oidc"].(map[string]any)
	doms, _ := oidc["sso_email_domains"].([]any)
	if len(doms) != 2 {
		t.Fatalf("domains: %v", doms)
	}
	// Legacy single string body (one textarea value) still parses to multiple domains.
	cfg["sso_email_domains"] = "one.sso.test\n@two.sso.test"
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("put sso string: %d", st)
	}
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/sso", nil, &got); st != 200 {
		t.Fatalf("get sso: %d", st)
	}
	oidc, _ = got["oidc"].(map[string]any)
	doms, _ = oidc["sso_email_domains"].([]any)
	if len(doms) != 2 {
		t.Fatalf("after string put: %v", doms)
	}
}

func TestAuthDiscoverMultipleDomains(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	cfg := map[string]any{
		"issuer":            "https://login.example.com",
		"client_id":         "cid",
		"client_secret":     "secret",
		"enabled":           true,
		"sso_email_domains": "alpha.multi.test beta.multi.test",
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("put sso: %d", st)
	}
	for _, email := range []string{"u@alpha.multi.test", "v@beta.multi.test"} {
		var out map[string]any
		if st := e.anon().do("POST", "/api/v1/auth/discover", map[string]string{"email": email}, &out); st != 200 {
			t.Fatalf("discover %s: %d", email, st)
		}
		if out["method"] != "sso" {
			t.Fatalf("%s: %v", email, out)
		}
	}
}

func TestSSOEmailDomainUniqueAcrossWorkspaces(t *testing.T) {
	e := setup(t)
	adminA := e.login("admin")
	cfg := map[string]any{"issuer": "https://idp.test", "client_id": "c", "client_secret": "s", "enabled": true, "sso_email_domains": []string{"shared.test"}}
	if st := adminA.do("PUT", "/api/v1/workspaces/ws-a/sso", cfg, nil); st != 200 {
		t.Fatalf("ws-a sso: %d", st)
	}
	// Second workspace: create ws-b member admin via seed - use wsB if exists
	wsB := e.wsB
	if wsB.Slug == "" {
		t.Skip("no ws-b in test env")
	}
	// login as admin on ws-b - env may only have ws-a admin; configure via service
	err := e.svc.PutIdP(ctx, wsB.ID, &core.IdPConfig{
		Issuer: "https://idp2.test", ClientID: "c2", ClientSecret: "s2", Enabled: true,
		SSOEmailDomains: core.SSOEmailDomainList{"shared.test"},
	})
	if err == nil {
		t.Fatal("expected domain conflict")
	}
	if !strings.Contains(err.Error(), "already used") {
		t.Fatalf("unexpected: %v", err)
	}
}
