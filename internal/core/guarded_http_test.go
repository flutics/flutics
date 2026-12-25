package core

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestGuardedHTTPClientBlocksLoopback proves the SSRF guard refuses to dial a
// loopback address even when a server is actually listening there. It is the
// same guard the OIDC SSO discovery and token-exchange paths now use.
func TestGuardedHTTPClientBlocksLoopback(t *testing.T) {
	f := setup(t)
	// The fixture config allowlists 127.0.0.1 for webhook delivery tests; clear
	// it so this proves the guard blocks loopback by default.
	f.s.Cfg.WebhookAllow = nil
	f.s.Cfg.EgressAllow = nil
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := f.s.GuardedHTTPClient(ctx, 0)
	if _, err := client.Get(srv.URL); err == nil {
		t.Fatalf("GuardedHTTPClient reached a loopback address (%s)", srv.URL)
	}
}
