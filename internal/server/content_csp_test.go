package server

import (
	"strings"
	"testing"

	"github.com/allanbr/meadow/internal/config"
	"github.com/allanbr/meadow/internal/core"
)

func TestContentCSPAllowsMediaPlayback(t *testing.T) {
	api := "https://meadow-demo.onrender.com"
	s := New(core.New(nil, nil, config.Config{PublicURL: api, ContentURL: "https://meadow-demo-content.onrender.com"}))
	csp := s.contentCSP("nonce-abc")
	for _, want := range []string{
		"default-src 'none'",
		"img-src 'self' data: blob:",
		"media-src 'self' blob: " + api,
		"connect-src " + api,
		"frame-ancestors " + api,
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP missing %q: %s", want, csp)
		}
	}
}
