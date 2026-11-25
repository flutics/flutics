package core

import "testing"

func TestOAuthScopesAllowCLIAPI(t *testing.T) {
	if OAuthScopesAllowCLIAPI(CLIOAuthScopes) {
		// ok
	} else {
		t.Fatal("CLI scopes should allow API")
	}
	if OAuthScopesAllowCLIAPI(DefaultMCPOAuthScopes) {
		t.Fatal("MCP-only scopes must not allow full API")
	}
}
