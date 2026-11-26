package core

import (
	"context"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestIsOAuthCIMDClientID(t *testing.T) {
	if !IsOAuthCIMDClientID("https://example.com/.well-known/oauth-client") {
		t.Fatal("https URL should be CIMD")
	}
	if IsOAuthCIMDClientID("https://example.com") {
		t.Fatal("bare origin rejected")
	}
	if IsOAuthCIMDClientID("http://example.com/x") {
		t.Fatal("http rejected")
	}
	if IsOAuthCIMDClientID("flt_dcr_abc") {
		t.Fatal("DCR id rejected")
	}
}

func TestOAuthCIMDLookupInjectedFetcher(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "oauth_cimd_lookup")
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)

	doc := "https://clients.example.test/acme/oauth.json"
	s.OAuthCIMDFetch = func(_ context.Context, u string) (*OAuthCIMDMetadata, error) {
		if u != doc {
			t.Fatalf("fetch url=%q", u)
		}
		return &OAuthCIMDMetadata{
			ClientID: doc, ClientName: "Acme app",
			RedirectURIs:            []string{"https://clients.example.test/callback"},
			TokenEndpointAuthMethod: "none",
			GrantTypes:              []string{"authorization_code"},
		}, nil
	}
	c, reason := s.LookupOAuthClient(ctx, doc)
	if c == nil || reason != "" {
		t.Fatalf("lookup: reason=%q err=%v", reason, c)
	}
	if c.RedirectURIs[0] != "https://clients.example.test/callback" {
		t.Fatal("redirects")
	}

	clearOAuthCIMDCache(t)
	s.OAuthCIMDFetch = func(context.Context, string) (*OAuthCIMDMetadata, error) {
		return &OAuthCIMDMetadata{
			ClientID: "https://other.example/x", RedirectURIs: []string{"https://clients.example.test/callback"},
			GrantTypes: []string{"authorization_code"}, TokenEndpointAuthMethod: "none",
		}, nil
	}
	if _, reason := s.LookupOAuthClient(ctx, doc); reason == "" || !strings.Contains(reason, "must match") {
		t.Fatalf("mismatch: %q", reason)
	}

	clearOAuthCIMDCache(t)
	s.OAuthCIMDFetch = func(context.Context, string) (*OAuthCIMDMetadata, error) {
		return &OAuthCIMDMetadata{
			ClientID: doc, RedirectURIs: []string{"https://evil.example/cb"},
			GrantTypes: []string{"authorization_code"}, TokenEndpointAuthMethod: "none",
		}, nil
	}
	if !s.OAuthRedirectOK(ctx, doc, "https://clients.example.test/callback") {
		t.Fatal("expected redirect mismatch")
	}
}

func clearOAuthCIMDCache(t *testing.T) {
	t.Helper()
	oauthCIMDCache.Range(func(k, _ any) bool {
		oauthCIMDCache.Delete(k)
		return true
	})
}
