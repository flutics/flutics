package server

import (
	"context"
	"net/http"

	"github.com/flutics/flutics/internal/metrics"
)

type httpRouteKey struct{}

// withHTTPRouteTemplate records the mux route template when outer middleware
// holds a different *http.Request than the one the mux matched (Pattern unset).
func withHTTPRouteTemplate(ctx context.Context, tmpl string) context.Context {
	if tmpl == "" {
		return ctx
	}
	return context.WithValue(ctx, httpRouteKey{}, tmpl)
}

func routeTemplate(r *http.Request, w http.ResponseWriter) string {
	if w != nil {
		if t := routeFromStatusWriter(w); t != "" {
			return t
		}
	}
	if p := r.Pattern; p != "" {
		return p
	}
	if v, ok := r.Context().Value(httpRouteKey{}).(string); ok && v != "" {
		return v
	}
	path := r.URL.Path
	if path == "" {
		return "/"
	}
	return "unmatched"
}

func routeFromStatusWriter(w http.ResponseWriter) string {
	for uw := w; uw != nil; {
		if sw, ok := uw.(*statusWriter); ok && sw.routeTmpl != "" {
			return sw.routeTmpl
		}
		u, ok := uw.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		uw = u.Unwrap()
	}
	return ""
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
