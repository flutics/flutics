package core

import (
	"strings"
	"testing"
)

func TestNormalizeOAuthScopesAcceptsCLILoginScopes(t *testing.T) {
	joined, err := NormalizeOAuthScopes(CLIOAuthScopes)
	if err != nil {
		t.Fatalf("CLIOAuthScopes: %v", err)
	}
	if len(joined) != len(CLIOAuthScopes) {
		t.Fatalf("got %d scopes, want %d", len(joined), len(CLIOAuthScopes))
	}
	param := strings.Join(CLIOAuthScopes, " ")
	got, err := NormalizeOAuthScopes(strings.Fields(param))
	if err != nil {
		t.Fatalf("CLI scope param %q: %v", param, err)
	}
	if len(got) != len(CLIOAuthScopes) {
		t.Fatalf("param normalize: got %v", got)
	}
}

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
