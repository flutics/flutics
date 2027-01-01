// Package server exposes Flutics over HTTP: the platform shell + JSON API (one
// origin), SCIM 2.0, OIDC SSO, the git webhook and the sandboxed content origin
// that serves app bundles.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flutics/flutics/internal/agenttools"
	"github.com/flutics/flutics/internal/cgroup"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/logx"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/opslog"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/telemetry"
	"github.com/flutics/flutics/internal/updater"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	sessionCookie = "flutics_session"
	maxBody       = 12 << 20
)

// AuthMode controls which principals may call a route.
type AuthMode int

const (
	Public    AuthMode = iota // no authentication
	User                      // session or personal API token
	Session                   // browser session only (cookie + CSRF)
	AppRT                     // short-lived app token (runtime calls)
	AppOrUser                 // app iframe token or session / PAT (scoped app API)
)

// InstanceAdmin marks routes for users with users.is_instance_admin, or for an
// instance service token carrying the same scope.
const InstanceAdmin = rbac.InstanceAdmin

// Route is one API endpoint. Every route under /api/v1/workspaces/{ws} must
// declare the permission it needs; the middleware enforces it before the handler runs.
type Route struct {
	Method string
	Path   string
	Auth   AuthMode
	Perm   string // workspace permission; "a|b" means any of
	H      func(*Ctx) error
}

// Principal is the authenticated caller.
type Principal struct {
	Kind      string // session | pat | service | app
	UserID    string
	Session   *core.Session
	Token     *core.APIToken
	OAuth     *core.OAuthAccessToken
	AppID     string
	AppWS     string
	AppEpoch  int64
	AppExpiry time.Time // when the app token stops being valid
	LinkToken string    // capability link embedded in app JWT (anonymous public apps)
	rawCookie string
}

// Ctx is passed to handlers.
type Ctx struct {
	W        http.ResponseWriter
	R        *http.Request
	P        *Principal
	WS       *core.Workspace
	Perms    rbac.Set
	External bool // workspace external member (no RBAC roles)
	Shared   bool // share-only principal: exact-path allowlist, no workspace perms
	s        *Server
}

// Server holds the HTTP handlers.
type Server struct {
	Svc    *core.Service
	Tel    *telemetry.Telemetry // nil: created on demand (tests)
	Upd    *updater.Updater     // nil: created on demand (tests)
	Node   string               // instance id
	routes []Route
	log    *slog.Logger
	oidc   *oidcCache
	// Draining is set on SIGTERM: /readyz answers 503 so the load balancer
	// stops sending new requests before the server shuts down.
	Draining atomic.Bool
	// CloseStreams ends the realtime streams and refuses new ones. Call it
	// before http.Server.Shutdown, which would wait for them.
	CloseStreams context.CancelFunc
	streams      context.Context
	// Degraded, when set, checks dependencies the server can run without (Redis).
	// A failure is reported by /readyz but never makes the instance unready.
	Degraded func(ctx context.Context) error
	// OperatorLogs is nil when FLUTICS_OPERATOR_LOG_STORE=off.
	OperatorLogs *opslog.Store

	agentToolsMu    sync.Mutex
	agentToolsCache map[string]agentToolsCacheEntry

	mpOnce    sync.Once
	mpClient  marketplaceCatalog
	mpInitErr error
	mpFake    marketplaceCatalog // tests only

	MemLevel func() cgroup.Level // nil: the container has no memory cap
	inflight atomic.Int32
}

type agentToolsCacheEntry struct {
	tools []*agenttools.Tool
	apps  []agenttools.App
	at    time.Time
}

// InvalidateAgentTools drops the per-user tool cache (publish, delete, settings
// change). Other instances call it from the flutics_apps_changed LISTEN handler.
func (s *Server) InvalidateAgentTools() {
	s.agentToolsMu.Lock()
	s.agentToolsCache = nil
	s.agentToolsMu.Unlock()
}

// New builds the server and its route table.
func New(svc *core.Service) *Server {
	s := &Server{Svc: svc, log: slog.Default(), oidc: newOIDCCache()}
	s.streams, s.CloseStreams = context.WithCancel(context.Background())
	s.routes = s.buildRoutes()
	return s
}

// Routes exposes the route table (used by tests to assert every endpoint is guarded).
func (s *Server) Routes() []Route { return s.routes }

func (c *Ctx) JSON(status int, v any) error {
	c.W.Header().Set("Content-Type", "application/json; charset=utf-8")
	c.W.WriteHeader(status)
	return json.NewEncoder(c.W).Encode(v)
}

func (c *Ctx) OK(v any) error { return c.JSON(200, v) }

func (c *Ctx) Bind(v any) error {
	dec := json.NewDecoder(io.LimitReader(c.R.Body, 1<<20))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil && err != io.EOF {
		return &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	return nil
}

func (c *Ctx) Param(n string) string { return c.R.PathValue(n) }

func (c *Ctx) Need(p string) error {
	if !c.Perms.Has(p) {
		return &core.Error{Status: 403, Msg: "missing permission " + p}
	}
	return nil
}

func writeErr(w http.ResponseWriter, err error) {
	status, body := 500, core.APIErrorBody(&core.Error{Status: 500, Code: "internal_error", Msg: "internal error"})
	if e, ok := core.AsError(err); ok {
		status = e.Status
		body = core.APIErrorBody(e)
		if e.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// clientIP returns the caller's address. X-Forwarded-For is only honoured when
// the direct peer is a trusted proxy (FLUTICS_TRUSTED_PROXIES, e.g. the ALB
// subnets): the list is walked from the right, skipping trusted hops, and the
// first untrusted address is the client. Without this every request behind a
// load balancer shares the balancer's address (and its sign-in rate limit).
func (s *Server) clientIP(r *http.Request) string {
	return ClientIP(r, s.Svc.Cfg.TrustedProxies)
}

// ClientIP implements clientIP for a list of trusted proxy prefixes.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isTrusted(peer.Unmap(), trusted) {
		return host
	}
	hops := []string{}
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, p := range strings.Split(h, ",") {
			if p = strings.TrimSpace(p); p != "" {
				hops = append(hops, p)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(hops[i])
		if err != nil {
			return host // malformed chain: fall back to the peer
		}
		if !isTrusted(a.Unmap(), trusted) {
			return a.Unmap().String()
		}
	}
	if len(hops) > 0 {
		if a, err := netip.ParseAddr(hops[0]); err == nil {
			return a.Unmap().String()
		}
	}
	return host
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Handler returns the platform origin handler (shell + API + SCIM + SSO + hooks + MCP).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	var root http.Handler
	mux.Handle("/mcp", s.mcpHTTP(func() http.Handler { return root }))
	s.mountCellAdmin(mux)
	s.mountOAuth(mux)
	for _, rt := range s.routes {
		rt := rt
		mux.HandleFunc(rt.Method+" "+rt.Path, func(w http.ResponseWriter, r *http.Request) { s.serveRoute(rt, w, r) })
	}
	s.mountSCIM(mux)
	mux.HandleFunc("GET /sso/{ws}/login", s.ssoLogin)
	mux.HandleFunc("GET /sso/callback", s.ssoCallback)
	mux.HandleFunc("POST /hooks/git", s.gitHook)
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /metrics", s.metrics)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, &core.Error{Status: 404, Msg: "no such endpoint"})
	})
	mux.HandleFunc("/", s.serveShell)
	root = s.middleware(s.orgMiddleware(s.sessionOrgMiddleware(mux)))
	return root
}

// healthz is liveness: the process is up and serving HTTP. It does not touch
// the database, so a database outage does not get healthy tasks killed.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("ok"))
}

// readyz is readiness: not draining, database reachable, migrations applied.
// Load balancer health checks use it.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	msg, ok := s.readyState(r.Context())
	metrics.SetReady(ok)
	if !ok {
		http.Error(w, msg, http.StatusServiceUnavailable)
		return
	}
	body, degraded := "ready", 0.0
	if s.Degraded != nil {
		if err := s.Degraded(r.Context()); err != nil {
			body, degraded = "ready (degraded: "+err.Error()+")", 1
		}
	}
	metrics.Degraded.Set(degraded)
	w.Write([]byte(body))
}

func (s *Server) readyState(ctx context.Context) (string, bool) {
	if s.Draining.Load() {
		return "draining", false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if s.Svc.Cfg.Cell.Mode {
		ctx = org.WithSystem(ctx)
	}
	if err := s.Svc.DB.Ping(ctx); err != nil {
		return "database unavailable", false
	}
	if p, err := db.Pending(org.WithSystem(ctx), s.Svc.DB); err != nil || len(p) > 0 {
		return "migrations pending", false
	}
	return "", true
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		// Server span first, so the access log below can carry its trace id.
		// With tracing off the global provider is a no-op and this costs nothing.
		// Extract first: without this the propagator set in tracing.Setup never
		// reads the incoming traceparent and every request starts a new trace.
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := otel.Tracer("flutics/http").Start(ctx, "HTTP "+r.Method,
			trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		r = r.WithContext(ctx)
		defer func() {
			if rec := recover(); rec != nil {
				s.log.ErrorContext(r.Context(), "panic", "err", rec, "stack", string(debug.Stack()))
				if r.Pattern == "" && strings.HasPrefix(r.URL.Path, "/api/") && sw.status < 400 {
					writeErr(sw, &core.Error{Status: 404, Msg: "no such endpoint"})
				} else if sw.status < 400 {
					writeErr(sw, errors.New("panic"))
				}
			}
			route := routeTemplate(r, sw)
			d := time.Since(start)
			if sw.stream { // its duration is not latency
				metrics.CountHTTP(route, r.Method, sw.status)
			} else {
				metrics.ObserveHTTP(route, r.Method, sw.status, d)
			}
			span.SetName(r.Method + " " + route)
			span.SetAttributes(attribute.Int("http.status_code", sw.status))
			if sw.status >= 500 {
				span.SetStatus(codes.Error, http.StatusText(sw.status))
			}
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				return
			}
			rm := core.RequestMetaFrom(r.Context())
			attrs := []any{
				"method", r.Method,
				"path", r.URL.Path,
				"route", route,
				"status", sw.status,
				"duration_ms", d.Milliseconds(),
			}
			if sc := span.SpanContext(); sc.IsValid() {
				attrs = append(attrs, "trace_id", sc.TraceID().String())
			}
			if rm.UserID != "" {
				attrs = append(attrs, "user_id", rm.UserID)
			}
			if rm.AppSlug != "" {
				attrs = append(attrs, "app_slug", rm.AppSlug)
			}
			if rm.CorrelationID != "" {
				attrs = append(attrs, "request_id", rm.CorrelationID)
			}
			s.log.InfoContext(r.Context(), "http.access", attrs...)
		}()
		h := w.Header()
		reqID := logx.RequestID(r.Header.Get("X-Request-Id"), events.NewID)
		h.Set("X-Request-Id", reqID)
		meta := core.RequestMeta{
			CorrelationID: reqID,
			IP:            s.clientIP(r),
			UserAgent:     r.UserAgent(),
		}
		if slug := strings.TrimSpace(r.PathValue("slug")); slug != "" {
			meta.AppSlug = slug
		}
		r = r.WithContext(core.WithRequestMeta(r.Context(), meta))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		s.setHSTS(h)
		if isCellHandoffBridge(r.URL.Path) {
			// Bridge page uses a tiny inline script to POST the fragment token (see internal/cell/handoff.go).
			h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		} else {
			h.Set("Content-Security-Policy", fmt.Sprintf("default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; frame-src %s; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'", s.hostContentOrigin(r)))
		}
		if !s.cors(sw, r) {
			return
		}
		done, ok := s.admit(r)
		if !ok {
			writeErr(sw, &core.Error{Status: 503, Code: "overloaded", Msg: "the server is short on memory; try again in a moment", RetryAfter: 2})
			return
		}
		defer done()
		r.Body = http.MaxBytesReader(sw, r.Body, requestBodyLimit(r))
		next.ServeHTTP(sw, r)
	})
}

// busyRequests is how many requests may run at once when memory is getting short.
const busyRequests = 48

// admit refuses a request when the container is about to run out of memory. Health checks and metrics always
// pass: a failed check would restart a server that is only busy. Realtime streams stay open for hours, so they
// do not take one of the busy slots.
func (s *Server) admit(r *http.Request) (done func(), ok bool) {
	done = func() {}
	if s.MemLevel == nil {
		return done, true
	}
	switch r.URL.Path {
	case "/healthz", "/readyz", "/metrics":
		return done, true
	}
	level := s.MemLevel()
	if level == cgroup.Full {
		return done, false
	}
	if strings.HasSuffix(r.URL.Path, "/realtime") {
		return done, true
	}
	if n := s.inflight.Add(1); level == cgroup.Busy && n > busyRequests {
		s.inflight.Add(-1)
		return done, false
	}
	return func() { s.inflight.Add(-1) }, true
}

func requestBodyLimit(r *http.Request) int64 {
	if isImportPath(r) {
		return importMaxBody
	}
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/deliveries") && strings.Contains(r.URL.Path, "/api/v1/w/") {
		return int64(core.DeliveryMaxBytes) + 1024
	}
	return maxBody
}

type statusWriter struct {
	http.ResponseWriter
	status    int
	n         int
	routeTmpl string // mux pattern for access logs (outer middleware may hold another *Request)
	stream    bool   // a long-lived response: left out of latency and wall-time metering
}

func (w *statusWriter) WriteHeader(s int) { w.status = s; w.ResponseWriter.WriteHeader(s) }

func (w *statusWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.n += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) setHSTS(h http.Header) {
	if age := s.Svc.Cfg.HSTSMaxAge; age > 0 {
		h.Set("Strict-Transport-Security", fmt.Sprintf("max-age=%d; includeSubDomains", age))
	}
}

// cors implements strict CORS: same-origin by default; the content origin may call
// the runtime endpoints with bearer app tokens (no cookies); an explicit allowlist
// may call the rest of the API with credentials.
func cellRequestOrigin(r *http.Request, cfg config.Config) (string, bool) {
	if !cfg.Cell.Mode {
		return "", false
	}
	ro, ok := core.RequestOrgFrom(r.Context())
	if !ok {
		return "", false
	}
	base := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cfg.Cell.BaseDomain), "."))
	host := strings.ToLower(stripPort(r.Host))
	if host != strings.ToLower(string(ro.Slug))+"."+base {
		return "", false
	}
	scheme := "https"
	if !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") && !strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "http") {
		if r.TLS != nil {
			scheme = "https"
		} else if cfg.InsecureCookies {
			scheme = "http"
		}
	} else if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "http") && cfg.InsecureCookies {
		scheme = "http"
	}
	return scheme + "://" + strings.ToLower(strings.TrimSpace(r.Host)), true
}

// hostContentOrigin is the content origin paired with the request's shell host.
// It runs before orgMiddleware, so the org comes from the Host header.
func (s *Server) hostContentOrigin(r *http.Request) string {
	slug, _ := orgHostSlug(stripPort(r.Host), s.Svc.Cfg.Cell.BaseDomain)
	return s.Svc.ContentOriginForSlug(slug)
}

func (s *Server) cors(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == s.Svc.Cfg.PublicURL {
		return true
	}
	if cellOrig, ok := cellRequestOrigin(r, s.Svc.Cfg); ok && origin == cellOrig {
		return true
	}
	h := w.Header()
	allowed := false
	for _, o := range s.Svc.Cfg.CORSOrigins {
		if o == origin {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CSRF-Token, X-Flutics-Filename")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			h.Add("Vary", "Origin")
			allowed = true
			break
		}
	}
	if !allowed && s.publicOAuthPath(r.URL.Path) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Add("Vary", "Origin")
		allowed = true
	} else if !allowed && origin == s.hostContentOrigin(r) && (strings.HasPrefix(r.URL.Path, "/api/v1/rt/") || strings.HasPrefix(r.URL.Path, "/api/v1/w/")) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Flutics-Filename")
		h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		h.Set("Access-Control-Max-Age", "600")
		h.Add("Vary", "Origin")
		allowed = true
	}
	if r.Method == http.MethodOptions {
		if allowed {
			w.WriteHeader(204)
		} else {
			w.WriteHeader(403)
		}
		return false
	}
	return true
}

func (s *Server) publicOAuthPath(path string) bool {
	if strings.HasPrefix(path, "/oauth/") || path == "/mcp" {
		return true
	}
	return path == "/.well-known/oauth-protected-resource" ||
		path == "/.well-known/oauth-protected-resource/mcp" ||
		path == "/.well-known/oauth-authorization-server"
}

func (s *Server) originAllowed(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		// Fall back to Referer; browsers always send one of them on unsafe requests.
		ref := r.Header.Get("Referer")
		if ref == "" {
			return true // non-browser clients
		}
		if u, err := url.Parse(ref); err == nil {
			o = u.Scheme + "://" + u.Host
		}
	}
	if o == s.Svc.Cfg.PublicURL {
		return true
	}
	if cellOrig, ok := cellRequestOrigin(r, s.Svc.Cfg); ok && o == cellOrig {
		return true
	}
	for _, a := range s.Svc.Cfg.CORSOrigins {
		if a == o {
			return true
		}
	}
	return false
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// authenticate resolves the caller from a bearer token or the session cookie.
func (s *Server) authenticate(r *http.Request, mode AuthMode) (*Principal, error) {
	ctx := r.Context()
	if mode == AppOrUser {
		if p, err := s.authenticateAppRT(r); err == nil {
			return p, nil
		}
		mode = User
	}
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if strings.HasPrefix(tok, "flt_pat_") {
			if mode == Session {
				return nil, &core.Error{Status: 403, Msg: "this endpoint requires a browser session"}
			}
			t, err := s.Svc.APITokenByRaw(ctx, tok)
			if err != nil || t.Kind != "personal" {
				return nil, &core.Error{Status: 401, Msg: "invalid or expired token"}
			}
			return &Principal{Kind: "pat", UserID: t.UserID, Token: t}, nil
		}
		if strings.HasPrefix(tok, "flt_svc_") {
			if mode == Session {
				return nil, &core.Error{Status: 403, Msg: "this endpoint requires a browser session"}
			}
			t, err := s.Svc.APITokenByRaw(ctx, tok)
			if err != nil || t.Kind != "service" {
				return nil, &core.Error{Status: 401, Msg: "invalid or expired token"}
			}
			return &Principal{Kind: "service", Token: t}, nil
		}
		if strings.HasPrefix(tok, "flt_oat_") {
			if mode == Session {
				return nil, &core.Error{Status: 403, Msg: "this endpoint requires a browser session"}
			}
			t, err := s.Svc.OAuthAccessTokenByRaw(ctx, tok, s.mcpResourceURL(r))
			if err != nil {
				return nil, &core.Error{Status: 401, Msg: "invalid or expired token"}
			}
			return &Principal{Kind: "oauth", UserID: t.UserID, OAuth: t}, nil
		}
		if mode != AppRT {
			return nil, &core.Error{Status: 401, Msg: "invalid token"}
		}
		return s.principalFromAppToken(ctx, tok)
	}
	ck, err := r.Cookie(sessionCookie)
	if err != nil || ck.Value == "" {
		return nil, &core.Error{Status: 401, Msg: "authentication required"}
	}
	sess, err := s.Svc.SessionByToken(ctx, ck.Value)
	if err != nil {
		return nil, &core.Error{Status: 401, Msg: "session expired"}
	}
	if unsafeMethod(r.Method) {
		if !s.originAllowed(r) {
			return nil, &core.Error{Status: 403, Msg: "cross-origin request rejected"}
		}
		if r.Header.Get("X-CSRF-Token") != sess.CSRF {
			return nil, &core.Error{Status: 403, Msg: "missing or invalid CSRF token"}
		}
	}
	return &Principal{Kind: "session", UserID: sess.UserID, Session: sess, rawCookie: ck.Value}, nil
}

func (s *Server) authenticateAppRT(r *http.Request) (*Principal, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil, &core.Error{Status: 401, Msg: "authentication required"}
	}
	tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if strings.HasPrefix(tok, "flt_pat_") || strings.HasPrefix(tok, "flt_svc_") || strings.HasPrefix(tok, "flt_oat_") {
		return nil, &core.Error{Status: 401, Msg: "invalid token"}
	}
	return s.principalFromAppToken(r.Context(), tok)
}

func (s *Server) principalFromAppToken(ctx context.Context, tok string) (*Principal, error) {
	c, err := s.Svc.Ring().ParseAppToken(tok)
	if err != nil {
		return nil, &core.Error{Status: 401, Msg: "invalid or expired app token"}
	}
	if c.Epoch != s.Svc.SharesEpoch(ctx, c.Workspace) {
		return nil, &core.Error{Status: 401, Msg: "app token was revoked"}
	}
	return &Principal{Kind: "app", UserID: c.Subject, AppID: strings.TrimPrefix(c.Audience[0], "app:"), AppWS: c.Workspace, AppEpoch: c.Epoch, AppExpiry: c.ExpiresAt.Time, LinkToken: c.LinkToken}, nil
}

func (s *Server) attachActor(ctx context.Context, p *Principal) context.Context {
	rm := core.RequestMetaFrom(ctx)
	rm.ActorKind = p.Kind
	rm.UserID = p.UserID
	if p.Token != nil {
		rm.TokenID = p.Token.ID
		rm.TokenName = p.Token.Name
	}
	if p.OAuth != nil {
		rm.TokenID = p.OAuth.ID
		rm.TokenName = "oauth:" + p.OAuth.ClientID
	}
	return core.WithRequestMeta(ctx, rm)
}

func apiRateLimitKey(p *Principal, ip string) string {
	limitKey := p.UserID
	if p.Kind == "service" && p.Token != nil {
		limitKey = "service:" + p.Token.ID
	} else if limitKey == "" {
		limitKey = "anon:" + ip
	}
	return "api:" + limitKey
}

func (s *Server) serveRoute(rt Route, w http.ResponseWriter, r *http.Request) {
	if sw, ok := w.(*statusWriter); ok {
		sw.routeTmpl = rt.Method + " " + rt.Path
	}
	ctx := r.Context()
	r = r.WithContext(withHTTPRouteTemplate(ctx, rt.Method+" "+rt.Path))
	c := &Ctx{W: w, R: r, s: s}
	limiter := s.Svc.Limiter
	if s.Svc.Cfg.DisableRateLimit {
		limiter.Disabled = true
	}
	if rt.Auth == Public {
		if strings.HasPrefix(rt.Path, "/api/v1/auth/") && unsafeMethod(r.Method) {
			if !limiter.AllowStrict(ctx, "auth:"+s.clientIP(r), 10, time.Minute) {
				writeErr(w, &core.Error{Status: 429, Code: "rate_limited", Msg: "too many attempts; try again in a minute"})
				return
			}
			if !s.originAllowed(r) {
				writeErr(w, &core.Error{Status: 403, Msg: "cross-origin request rejected"})
				return
			}
		}
		if err := rt.H(c); err != nil {
			s.handleErr(w, r, err)
		}
		return
	}
	p, err := s.authenticate(r, rt.Auth)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.rejectExternalPrincipal(ctx, p, rt); err != nil {
		writeErr(w, err)
		return
	}
	if p.Kind == "app" && rt.Auth != AppRT && rt.Auth != AppOrUser {
		writeErr(w, &core.Error{Status: 403, Msg: "app tokens cannot call this endpoint"})
		return
	}
	if p.Kind == "oauth" && !mcpLoopbackFrom(ctx) {
		scopes := []string{}
		if p.OAuth != nil {
			scopes = p.OAuth.Scopes
		}
		if !core.OAuthScopesAllowCLIAPI(scopes) {
			writeErr(w, &core.Error{Status: 403, Msg: "oauth tokens are only valid for MCP"})
			return
		}
	}
	if !limiter.Allow(ctx, apiRateLimitKey(p, s.clientIP(r)), 1200, time.Minute) {
		writeErr(w, &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"})
		return
	}
	c.P = p
	ctx = s.attachActor(ctx, p)
	c.R = r.WithContext(ctx)
	if wsKey := r.PathValue("ws"); wsKey != "" {
		ws, err := s.Svc.GetWorkspace(ctx, wsKey)
		if err != nil {
			writeErr(w, &core.Error{Status: 404, Msg: "workspace not found"})
			return
		}
		if p.Kind == "app" {
			if p.AppWS != ws.ID {
				writeErr(w, &core.Error{Status: 404, Msg: "not found"})
				return
			}
			c.WS = ws
			if err := rt.H(c); err != nil {
				s.handleErr(w, r, err)
			}
			return
		}
		if p.Token != nil && p.Token.WorkspaceID != nil && *p.Token.WorkspaceID != ws.ID {
			writeErr(w, &core.Error{Status: 403, Msg: "token is not valid for this workspace"})
			return
		}
		if p.Kind == "service" {
			// An instance service token has no workspace binding and may act on
			// any workspace; a workspace token only on its own.
			if p.Token.WorkspaceID != nil && *p.Token.WorkspaceID != ws.ID {
				writeErr(w, &core.Error{Status: 403, Msg: "service token is not valid for this workspace"})
				return
			}
			perms := rbac.Set{}
			for _, scope := range p.Token.Scopes {
				if rbac.Valid(scope) {
					perms[scope] = true
				}
			}
			c.WS, c.Perms = ws, perms
		} else {
			perms, err := rbac.Effective(ctx, s.Svc.DB, p.UserID, ws.ID)
			if err != nil {
				writeErr(w, err)
				return
			}
			if len(perms) == 0 {
				ext, _ := s.Svc.IsExternalMember(ctx, ws.ID, p.UserID)
				if ext {
					c.WS, c.External, c.Perms = ws, true, rbac.Set{}
				} else if s.Svc.UserHasAnyShareInWorkspace(ctx, ws.ID, p.UserID) {
					// Share-only principal (spec §8g-1): empty Perms, exact-path
					// allowlist below. A share never becomes a workspace permission.
					c.WS, c.Shared, c.Perms = ws, true, rbac.Set{}
				} else {
					writeErr(w, &core.Error{Status: 404, Msg: "workspace not found"})
					return
				}
			} else {
				if p.Token != nil {
					perms = perms.Intersect(p.Token.Scopes)
				}
				if p.OAuth != nil {
					perms = perms.Intersect(p.OAuth.Scopes)
				}
				c.WS, c.Perms = ws, perms
			}
		}
	} else if strings.HasPrefix(rt.Path, "/api/v1/org/") {
		if p.Kind == "service" {
			writeErr(w, &core.Error{Status: 403, Msg: "service tokens cannot call org endpoints"})
			return
		}
		if s.Svc.IsInstanceAdmin(ctx, p.UserID) {
			c.Perms = rbac.Set{}
			for _, scope := range rbac.All() {
				c.Perms[scope] = true
			}
		} else {
			perms, err := rbac.EffectiveOrg(ctx, s.Svc.DB, p.UserID)
			if err != nil {
				writeErr(w, err)
				return
			}
			if p.Token != nil {
				perms = perms.Intersect(p.Token.Scopes)
			}
			if p.OAuth != nil {
				perms = perms.Intersect(p.OAuth.Scopes)
			}
			c.Perms = perms
		}
	} else if p.Kind == "service" {
		// An instance service token (no workspace binding) may call instance-scope
		// routes when it carries instance:admin — that is what makes one CI
		// credential able to plan and apply infra for every environment. It is not
		// a user, so the is_instance_admin check below can never pass for it; the
		// scope is the grant. A workspace-bound token must not reach instance
		// scope, or it would escape its own tenant.
		perms := rbac.Set{}
		for _, scope := range p.Token.Scopes {
			perms[scope] = true
		}
		if p.Token.WorkspaceID != nil || !perms.Has(rbac.InstanceAdmin) {
			writeErr(w, &core.Error{Status: 403, Msg: "service tokens require a workspace endpoint"})
			return
		}
		c.Perms = perms
	}
	if p.Kind == "service" && rt.Perm == "" {
		writeErr(w, &core.Error{Status: 403, Msg: "service token requires an explicit permission"})
		return
	}
	if c.Shared {
		if !sharedRouteAllowed(rt.Method, rt.Path) {
			writeErr(w, &core.Error{Status: 404, Msg: "not found"})
			return
		}
	} else if rt.Perm == InstanceAdmin {
		// A service token only reaches here with instance:admin already enforced
		// above, so the branch below covers every remaining principal: a user, who
		// needs the flag.
		if p.Kind != "service" && !s.Svc.IsInstanceAdmin(ctx, p.UserID) {
			writeErr(w, &core.Error{Status: 403, Msg: "instance administrators only"})
			return
		}
	} else if rt.Perm != "" {
		if c.Perms == nil {
			writeErr(w, &core.Error{Status: 500, Msg: "route misconfigured"})
			return
		}
		ok := false
		for _, need := range strings.Split(rt.Perm, "|") {
			if need == externalPerm && c.External {
				ok = true
				continue
			}
			if c.External {
				continue
			}
			if c.Perms != nil && c.Perms.Has(need) {
				ok = true
			}
		}
		if !ok {
			wsID := ""
			if c.WS != nil {
				wsID = c.WS.ID
			}
			actor := ""
			if p != nil {
				actor = p.UserID
			}
			s.Svc.AuditDenied(ctx, wsID, actor, "permission.denied", rt.Path, 403, map[string]any{"permission": rt.Perm})
			writeErr(w, &core.Error{Status: 403, Msg: "missing permission " + rt.Perm})
			return
		}
	}
	if err := rt.H(c); err != nil {
		s.handleErr(w, r, err)
	}
}

func (s *Server) handleErr(w http.ResponseWriter, r *http.Request, err error) {
	if _, ok := core.AsError(err); !ok {
		s.log.Error("handler error", "path", r.URL.Path, "err", err)
	}
	writeErr(w, err)
}

// serveShell serves the built React shell with SPA fallback.
func (s *Server) serveShell(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	if s.maybeRedirectCentralLogin(w, r) {
		return
	}
	dir := s.Svc.Cfg.WebDir
	clean := filepath.Clean("/" + r.URL.Path)
	p := filepath.Join(dir, clean)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, p)
		return
	}
	index := filepath.Join(dir, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.Error(w, "web shell not built: run `npm run build` in web/", 503)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, val string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: val, Path: "/", HttpOnly: true, Secure: !s.Svc.Cfg.InsecureCookies,
		SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

func (s *Server) telemetry() *telemetry.Telemetry {
	if s.Tel != nil {
		return s.Tel
	}
	return telemetry.New(s.Svc, s.Node, s.log)
}
