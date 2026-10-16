package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/meadow/internal/config"
	"github.com/flutics/meadow/internal/core"
)

func TestHSTS_onShellAndContent(t *testing.T) {
	cfg := config.Load()
	cfg.HSTSMaxAge = 31536000
	svc := &core.Service{Cfg: cfg}
	s := New(svc)

	for name, h := range map[string]http.Handler{"shell": s.Handler(), "content": s.ContentHandler()} {
		t.Run(name, func(t *testing.T) {
			path := "/healthz"
			if name == "shell" {
				path = "/healthz"
			}
			req := httptest.NewRequest("GET", path, nil)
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
