package server

import (
	"context"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
)

func TestContentCSPAllowsMediaPlayback(t *testing.T) {
	api := "https://flutics-demo.onrender.com"
	s := New(core.New(nil, nil, config.Config{PublicURL: api, ContentURL: "https://flutics-demo-content.onrender.com"}))
	csp := s.contentCSP(context.Background(), "nonce-abc")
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
