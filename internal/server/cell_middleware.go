package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

func isCellHandoffBridge(path string) bool {
	return path == "/_cell/v1/session/handoff"
}

func cellAdminPath(path string) bool {
	if !strings.HasPrefix(path, "/_cell/v1/") {
		return false
	}
	return !strings.HasPrefix(path, "/_cell/v1/session/handoff")
}

// orgScopedPath strips /orgs/{slug}/sso or /orgs/{slug}/scim when present.
func orgScopedPath(path string) (slug, rest string, ok bool) {
	if !strings.HasPrefix(path, "/orgs/") {
		return "", "", false
	}
	rest = strings.TrimPrefix(path, "/orgs/")
	i := strings.Index(rest, "/")
	if i <= 0 {
		return "", "", false
	}
	slug = rest[:i]
	rest = rest[i:]
	if !strings.HasPrefix(rest, "/sso/") && rest != "/sso/callback" &&
		!strings.HasPrefix(rest, "/scim/v2") {
		return "", "", false
	}
	return slug, rest, true
}

// contentOrgMiddleware resolves the org on the content listener, whose hosts live
// under FLUTICS_CONTENT_BASE_DOMAIN when set. The shell origin stays on the cell base domain.
func (s *Server) contentOrgMiddleware(next http.Handler) http.Handler {
	base := s.Svc.Cfg.Cell.ContentBaseDomain
	if base == "" {
		return s.orgMiddleware(next)
	}
	return s.orgMiddlewareOn(base, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Drop the request-derived (content) origin so shell links use the cell base domain.
		if ro, ok := core.RequestOrgFrom(r.Context()); ok {
			scheme := "https"
			if s.Svc.Cfg.InsecureCookies {
				scheme = "http"
			}
			shell := scheme + "://" + string(ro.Slug) + "." + strings.ToLower(strings.TrimSuffix(s.Svc.Cfg.Cell.BaseDomain, "."))
			r = r.WithContext(core.WithRequestPublicOrigin(r.Context(), shell))
		}
		next.ServeHTTP(w, r)
	}))
}

func (s *Server) orgMiddleware(next http.Handler) http.Handler {
	return s.orgMiddlewareOn(s.Svc.Cfg.Cell.BaseDomain, next)
}

func (s *Server) orgMiddlewareOn(hostBase string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		cell := s.Svc.Cfg.Cell
		if pathSlug, rest, pathOrg := orgScopedPath(r.URL.Path); pathOrg {
			if !cell.Mode {
				http.NotFound(w, r)
				return
			}
			if err := s.applyOrgFromSlug(w, r, pathSlug, &ctx); err != nil {
				return
			}
			ctx = core.WithOrgURLInPath(ctx)
			if hostSlug, hostOK := orgHostSlug(stripPort(r.Host), cell.BaseDomain); hostOK && hostSlug != pathSlug {
				writeCellJSON(w, 404, map[string]string{"error": "not_found"})
				return
			}
			r.URL.Path = rest
			r = r.WithContext(ctx)
			s.serveWithCellMetering(w, r, next)
			return
		}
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
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/healthz" {
			ctx = org.WithSystem(ctx)
			r = r.WithContext(ctx)
			next.ServeHTTP(w, r)
			return
		}
		host := stripPort(r.Host)
		slugStr, ok := orgHostSlug(host, hostBase)
		if !ok {
			writeCellNotFound(w, r)
			return
		}
		if err := s.applyOrgFromSlug(w, r, slugStr, &ctx); err != nil {
			return
		}
		r = r.WithContext(ctx)
		s.serveWithCellMetering(w, r, next)
	})
}

func (s *Server) applyOrgFromSlug(w http.ResponseWriter, r *http.Request, slugStr string, ctx *context.Context) error {
	slug, err := org.ParseSlug(slugStr)
	if err != nil {
		if err == org.ErrReservedSlug {
			writeCellNotFound(w, r)
			return err
		}
		writeCellNotFound(w, r)
		return err
	}
	o, err := s.Svc.LookupOrgBySlug(org.WithSystem(*ctx), slug)
	if err != nil {
		if err == core.ErrNotFound {
			writeCellNotFound(w, r)
			return err
		}
		if _, ok := core.AsError(err); ok {
			writeCellNotFound(w, r)
			return err
		}
		writeErr(w, err)
		return err
	}
	if o.Status == org.StatusSuspended {
		writeCellSuspended(w, r)
		return core.ErrNotFound
	}
	ro := &core.RequestOrg{Org: *o}
	*ctx = core.WithRequestOrg(*ctx, ro)
	*ctx = core.WithRequestPublicOrigin(*ctx, requestOrigin(s, r))
	return nil
}

func (s *Server) serveWithCellMetering(w http.ResponseWriter, r *http.Request, next http.Handler) {
	start := time.Now()
	var meterSW *statusWriter
	if sw, ok := w.(*statusWriter); ok {
		meterSW = sw
	}
	defer func() {
		if s.Svc.Meter != nil && s.Svc.Cfg.Cell.Mode {
			if id, ok := org.FromContext(r.Context()); ok {
				if meterSW == nil || !meterSW.stream {
					s.Svc.Meter.ObserveRequest(id, time.Since(start))
				}
				if meterSW != nil && meterSW.n > 0 {
					s.Svc.Meter.ObserveEgress(id, meterSW.n)
				}
			}
		}
	}()
	next.ServeHTTP(w, r)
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
			writeCellJSON(w, 401, map[string]string{"error": "unauthorized"})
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

func wantsHTMLResponse(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if !strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html") {
		return false
	}
	p := r.URL.Path
	if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/mcp") || strings.HasPrefix(p, "/_cell/") {
		return false
	}
	return true
}

const cellNotFoundHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Flutics</title>
<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem;color:#1a1a1a}
h1{font-size:1.25rem;font-weight:600}</style></head>
<body><h1>404 — Organization not found</h1></body></html>`

const cellSuspendedHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Flutics</title>
<style>body{font-family:system-ui,sans-serif;max-width:32rem;margin:4rem auto;padding:0 1rem;color:#1a1a1a}
h1{font-size:1.25rem;font-weight:600}p{color:#555;font-size:.875rem}</style></head>
<body><h1>403 — Organization suspended</h1>
<p>This organization is not available.</p>
<p><code>org_suspended</code></p></body></html>`

func writeCellNotFound(w http.ResponseWriter, r *http.Request) {
	if wantsHTMLResponse(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(cellNotFoundHTML))
		return
	}
	writeCellJSON(w, 404, map[string]string{"error": "not_found"})
}

func writeCellSuspended(w http.ResponseWriter, r *http.Request) {
	if wantsHTMLResponse(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(cellSuspendedHTML))
		return
	}
	writeCellJSON(w, 403, map[string]string{"error": "org_suspended"})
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
