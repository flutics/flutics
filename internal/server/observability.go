package server

import (
	"net/http"

	"github.com/meadow-platform/meadow/internal/metrics"
)

func routeTemplate(r *http.Request) string {
	if p := r.Pattern; p != "" {
		return p
	}
	path := r.URL.Path
	if path == "" {
		return "/"
	}
	return "unmatched"
}

func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	cfg := s.Svc.Cfg
	if !cfg.Metrics {
		http.NotFound(w, r)
		return
	}
	if metrics.UnauthorizedMetrics(true, cfg.MetricsToken, r.Header.Get("Authorization")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	metrics.Handler().ServeHTTP(w, r)
}
