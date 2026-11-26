package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func loadCIMDFixture(t *testing.T, name string) *OAuthCIMDMetadata {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var meta OAuthCIMDMetadata
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	return &meta
}

func TestChatGPTCIMDFixtureAccepted(t *testing.T) {
	meta := loadCIMDFixture(t, "chatgpt_cimd_client.json")
	auth, name, err := validateCIMDClientMetadata(meta.ClientID, meta)
	if err != nil {
		t.Fatalf("platform doc rejected: %v", err)
	}
	if auth != oauthAuthMethodNone {
		t.Fatalf("auth=%q want none", auth)
	}
	if name != "ChatGPT" {
		t.Fatalf("name=%q", name)
	}
}

func TestChatGPTCIMDCallbackFixtureAccepted(t *testing.T) {
	meta := loadCIMDFixture(t, "chatgpt_cimd_callback_client.json")
	if _, _, err := validateCIMDClientMetadata(meta.ClientID, meta); err != nil {
		t.Fatalf("callback doc: %v", err)
	}
}

func TestChatGPTCIMDRejectsPrivateKeyJWTWithoutNone(t *testing.T) {
	meta := loadCIMDFixture(t, "chatgpt_cimd_client.json")
	meta.TokenEndpointAuthMethodsSupported = []string{"private_key_jwt"}
	if _, _, err := validateCIMDClientMetadata(meta.ClientID, meta); err == nil {
		t.Fatal("expected reject when none not supported")
	}
}

func TestChatGPTCIMDLookupWithFixture(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "oauth_cimd_chatgpt")
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	meta := loadCIMDFixture(t, "chatgpt_cimd_client.json")
	doc := meta.ClientID
	clearOAuthCIMDCaches(t)
	s.OAuthCIMDFetch = func(_ context.Context, u string) (*OAuthCIMDMetadata, error) {
		if u != doc {
			t.Fatalf("url=%q", u)
		}
		cp := *meta
		return &cp, nil
	}
	c, reason := s.LookupOAuthClient(ctx, doc)
	if c == nil || reason != "" {
		t.Fatalf("lookup: client=%v reason=%q", c, reason)
	}
	if c.TokenEndpointAuthMethod != oauthAuthMethodNone {
		t.Fatalf("token auth=%q", c.TokenEndpointAuthMethod)
	}
}

func TestCIMDNegativeCache(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "oauth_cimd_neg")
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	doc := "https://clients.example.test/bad.json"
	clearOAuthCIMDCaches(t)
	s.OAuthCIMDFetch = func(context.Context, string) (*OAuthCIMDMetadata, error) {
		return nil, oauthErrf(400, "invalid_client_metadata", "token_endpoint_auth_method not supported")
	}
	if _, reason := s.LookupOAuthClient(ctx, doc); reason != "auth_method_unsupported" {
		t.Fatalf("first: %q", reason)
	}
	s.OAuthCIMDFetch = func(context.Context, string) (*OAuthCIMDMetadata, error) {
		t.Fatal("fetch should not run while negative cache is warm")
		return nil, nil
	}
	if _, reason := s.LookupOAuthClient(ctx, doc); reason != "auth_method_unsupported" {
		t.Fatalf("cached: %q", reason)
	}
}

func clearOAuthCIMDCaches(t *testing.T) {
	t.Helper()
	oauthCIMDCache.Range(func(k, _ any) bool {
		oauthCIMDCache.Delete(k)
		return true
	})
	oauthCIMDNegCache.Range(func(k, _ any) bool {
		oauthCIMDNegCache.Delete(k)
		return true
	})
}
