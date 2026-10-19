package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/core"
)

func TestHSTS_onShellAndContent(t *testing.T) {
	cfg := config.Load()
	cfg.HSTSMaxAge = 31536000
	svc := &core.Service{Cfg: cfg}
	s := New(svc)

	for name, h := range map[string]http.Handler{"shell": s.Handler(), "content": s.ContentHandler()} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/healthz", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			got := rec.Header().Get("Strict-Transport-Security")
			want := "max-age=31536000; includeSubDomains"
			if got != want {
				t.Fatalf("HSTS %q want %q", got, want)
			}
		})
	}
}

func TestHSTS_disabled(t *testing.T) {
	cfg := config.Load()
	cfg.Env = ""
	cfg.HSTSMaxAge = 0
	s := New(&core.Service{Cfg: cfg})
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if h := rec.Header().Get("Strict-Transport-Security"); h != "" {
		t.Fatalf("unexpected HSTS %q", h)
	}
}
