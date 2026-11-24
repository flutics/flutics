package server

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/org"
)

func cellAdminPath(path string) bool {
	if !strings.HasPrefix(path, "/_cell/v1/") {
		return false
	}
	return !strings.HasPrefix(path, "/_cell/v1/session/handoff")
}

func (s *Server) orgMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		cell := s.Svc.Cfg.Cell
		if !cell.Mode {
			ctx = org.WithContext(ctx, org.DefaultID)
			r = r.WithContext(ctx)
			s.serveWithCellMetering(w, r, next)
			return
		}
		if cellAdminPath(r.URL.Path) {
			ctx = org.WithSystem(ctx)
			r = r.WithContext(ctx)
			next.ServeHTTP(w, r)
			return
		}
		host := stripPort(r.Host)
		slugStr, ok := orgHostSlug(host, cell.BaseDomain)
		if !ok {
			http.NotFound(w, r)
			return
		}
		slug, err := org.ParseSlug(slugStr)
		if err != nil {
			if err == org.ErrReservedSlug {
				http.NotFound(w, r)
				return
			}
			writeCellJSON(w, 404, map[string]string{"error": "not_found"})
			return
		}
		o, err := s.Svc.LookupOrgBySlug(org.WithSystem(ctx), slug)
		if err != nil {
			if err == core.ErrNotFound {
				writeCellJSON(w, 404, map[string]string{"error": "not_found"})
				return
			}
			if _, ok := core.AsError(err); ok {
				writeCellJSON(w, 404, map[string]string{"error": "not_found"})
				return
			}
			writeErr(w, err)
			return
		}
		if o.Status == org.StatusSuspended {
			writeCellJSON(w, 403, map[string]string{"error": "org_suspended"})
			return
		}
		ro := &core.RequestOrg{Org: *o}
		ctx = core.WithRequestOrg(ctx, ro)
		r = r.WithContext(ctx)
		s.serveWithCellMetering(w, r, next)
	})
}

func (s *Server) serveWithCellMetering(w http.ResponseWriter, r *http.Request, next http.Handler) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, status: 200}
	defer func() {
		if s.Svc.Meter != nil && s.Svc.Cfg.Cell.Mode {
			if id, ok := org.FromContext(r.Context()); ok {
				s.Svc.Meter.ObserveRequest(id, time.Since(start))
				if sw.n > 0 {
					s.Svc.Meter.ObserveEgress(id, sw.n)
				}
			}
		}
	}()
	next.ServeHTTP(sw, r)
}

func (s *Server) sessionOrgMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Svc.Cfg.Cell.Mode {
			next.ServeHTTP(w, r)
			return
		}
		ck, err := r.Cookie(sessionCookie)
		if err != nil || ck.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		reqOrg, ok := core.RequestOrgFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		sess, err := s.Svc.SessionByToken(r.Context(), ck.Value)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		if sess.OrgID != "" && sess.OrgID != reqOrg.ID.String() {
			writeCellJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func orgHostSlug(host, base string) (string, bool) {
	host = strings.ToLower(strings.TrimSpace(host))
	base = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(base), "."))
	if base == "" || !strings.HasSuffix(host, "."+base) {
		return "", false
	}
	sub := strings.TrimSuffix(host, "."+base)
	if sub == "" || strings.Contains(sub, ".") {
		return "", false
	}
	return sub, true
}

func stripPort(host string) string {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		return host
	}
	return h
}

func writeCellJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func contentHostAppOrg(host, contentBase string) (orgSlug, wsSlug string, ok bool) {
	contentBase = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(contentBase), "."))
	host = strings.ToLower(stripPort(host))
	if !strings.HasSuffix(host, "."+contentBase) {
		return "", "", false
	}
	rest := strings.TrimSuffix(host, "."+contentBase)
	parts := strings.Split(rest, ".")
	if len(parts) != 2 {
		return "", "", false
	}
	return parts[1], parts[0], true
}
