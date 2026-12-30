package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/approute"
	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/logx"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/toolchain"
)

// The content origin (e.g. http://127.0.0.1:8081, in production a separate
// registrable domain) serves sandboxed app documents, app bundles and the shared
// toolchain (React, antd, SDK) under a strict CSP. It never sees platform cookies.

var (
	slugRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
	tcFileRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+\.(js|css|map)$`)
)

// ToolchainModules lists the bare specifiers provided to apps via the import map.
var ToolchainModules = map[string]string{
	"react":             "react.js",
	"react/jsx-runtime": "react-jsx-runtime.js",
	"react-dom":         "react-dom.js",
	"react-dom/client":  "react-dom-client.js",
	"antd":              "antd.js",
	"@ant-design/icons": "icons.js",
	"dayjs":             "dayjs.js",
	"i18next":           "i18next.js",
	"react-i18next":     "react-i18next.js",
	"@flutics/sdk":      "sdk.js",
}

// ContentHandler serves the content origin.
func (s *Server) ContentHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /w/{ws}/apps/{slug}/v/{version}/app.js", s.appBundleQualified)
	mux.HandleFunc("GET /w/{ws}/apps/{slug}/{$}", s.appHostQualified)
	mux.HandleFunc("GET /tc/{ver}/{file}", s.toolchainFile)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /p/{path...}", s.contentPublicRedirect)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	return s.contentOrgMiddleware(s.contentMiddleware(mux))
}

func (s *Server) contentMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		defer func() {
			if rec := recover(); rec != nil {
				s.log.ErrorContext(r.Context(), "panic", "err", rec, "stack", string(debug.Stack()))
				http.Error(sw, "internal error", http.StatusInternalServerError)
			}
			route := routeTemplate(r, sw)
			d := time.Since(start)
			metrics.ObserveHTTP(route, r.Method, sw.status, d)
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
				"listener", "content",
			}
			if rm.AppSlug != "" {
				attrs = append(attrs, "app_slug", rm.AppSlug)
			}
			if rm.CorrelationID != "" {
				attrs = append(attrs, "request_id", rm.CorrelationID)
			}
			s.log.InfoContext(r.Context(), "http.access", attrs...)
		}()
		reqID := logx.RequestID(r.Header.Get("X-Request-Id"), events.NewID)
		w.Header().Set("X-Request-Id", reqID)
		meta := core.RequestMeta{
			CorrelationID: reqID,
			IP:            s.clientIP(r),
			UserAgent:     r.UserAgent(),
		}
		if slug := strings.TrimSpace(r.PathValue("slug")); slug != "" {
			meta.AppSlug = slug
		}
		r = r.WithContext(core.WithRequestMeta(r.Context(), meta))
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-site")
		s.setHSTS(h)
		h.Set("Content-Security-Policy", s.contentCSP(r.Context(), ""))
		next.ServeHTTP(sw, r)
	})
}

func (s *Server) contentCSP(ctx context.Context, nonce string) string {
	script := "'self'"
	if nonce != "" {
		script += " 'nonce-" + nonce + "'"
	}
	api := s.Svc.PublicShellOrigin(ctx)
	return fmt.Sprintf("default-src 'none'; script-src %s; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src %s; media-src 'self' blob: %s; frame-ancestors %s; base-uri 'none'; form-action 'none'; object-src 'none'",
		script, api, api, api)
}

type hostConfig struct {
	App       string `json:"app"`
	AppID     string `json:"app_id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Toolchain string `json:"toolchain"`
	Bundle    string `json:"bundle"`
	API       string `json:"api"`
	Shell     string `json:"shell"`
}

func (s *Server) appHostQualified(w http.ResponseWriter, r *http.Request) {
	ws, slug := r.PathValue("ws"), r.PathValue("slug")
	if !slugRe.MatchString(ws) || !slugRe.MatchString(slug) {
		http.NotFound(w, r)
		return
	}
	a, err := s.Svc.FindAppOnContentOrigin(r.Context(), ws, slug)
	if err != nil || a.Kind != "app" || a.BundleKey == "" {
		http.NotFound(w, r)
		return
	}
	s.renderAppHost(w, r, a)
}

func (s *Server) renderAppHost(w http.ResponseWriter, r *http.Request, a *core.AppRef) {
	tc := a.Toolchain
	if tc == "" {
		tc = s.Svc.Cfg.Toolchain
	}
	nonce := auth.NewToken("")
	buildID := ""
	if m, ok := toolchain.LoadManifest(s.Svc.Cfg.ToolchainDir, tc); ok {
		buildID = m.BuildID
	}
	imports := map[string]string{}
	for spec, file := range ToolchainModules {
		imports[spec] = toolchain.ItemURL(tc, file, buildID)
	}
	tcHostCSS := toolchain.ItemURL(tc, "host.css", buildID)
	tcHostJS := toolchain.ItemURL(tc, "host.js", buildID)
	im, _ := json.Marshal(map[string]any{"imports": imports})
	bundlePath := a.ContentPath + "/v/" + a.Version + "/app.js"
	wsSlug := r.PathValue("ws")
	shell := s.Svc.PublicShellOrigin(r.Context())
	cfg, _ := json.Marshal(hostConfig{App: a.Slug, AppID: a.ID, Name: a.Name, Version: a.Version, Toolchain: tc,
		Bundle: bundlePath, API: approute.AppAPIBase(shell, wsSlug, a.Slug), Shell: shell})
	// JSON inside <script> must not be able to close the tag.
	safe := strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`)
	w.Header().Set("Content-Security-Policy", s.contentCSP(r.Context(), nonce))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprintf(w, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<link rel="stylesheet" href="%s">
<script type="importmap" nonce="%s">%s</script>
<script type="application/json" id="flutics-config">%s</script>
<script type="module" nonce="%s" src="%s"></script>
</head>
<body><div id="root"></div></body>
</html>
`, html.EscapeString(a.Name), tcHostCSS, nonce, safe.Replace(string(im)), safe.Replace(string(cfg)), nonce, tcHostJS)
}

func (s *Server) appBundleQualified(w http.ResponseWriter, r *http.Request) {
	ws, slug, ver := r.PathValue("ws"), r.PathValue("slug"), r.PathValue("version")
	if !slugRe.MatchString(ws) || !slugRe.MatchString(slug) || !versionRe.MatchString(ver) {
		http.NotFound(w, r)
		return
	}
	a, err := s.Svc.FindAppOnContentOrigin(r.Context(), ws, slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveAppBundle(w, r, a.ID, ver)
}

func (s *Server) serveAppBundle(w http.ResponseWriter, r *http.Request, appID, ver string) {
	var key *string
	err := s.Svc.DB.QueryRow(r.Context(), `select v.bundle_key from flutics.app_versions v
		where v.app_id = $1 and v.version = $2 order by v.published_at desc limit 1`, appID, ver).Scan(&key)
	if err != nil || key == nil {
		http.NotFound(w, r)
		return
	}
	// Active storage is tried first; older publishes may have bytes only in flutics.blobs.
	var b []byte
	b, err = s.Svc.Store.Get(r.Context(), *key)
	if errors.Is(err, storage.ErrNotFound) {
		err = s.Svc.DB.QueryRow(r.Context(), `select data from flutics.blobs where key = $1`, *key).Scan(&b)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(b)
}

func (s *Server) toolchainFile(w http.ResponseWriter, r *http.Request) {
	ver, file := r.PathValue("ver"), r.PathValue("file")
	if !versionRe.MatchString(ver) || !tcFileRe.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(s.Svc.Cfg.ToolchainDir, ver, file)
	if _, err := os.Stat(p); err != nil {
		http.NotFound(w, r)
		return
	}
	switch filepath.Ext(file) {
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	}
	buildID := ""
	if m, ok := toolchain.LoadManifest(s.Svc.Cfg.ToolchainDir, ver); ok {
		buildID = m.BuildID
	}
	w.Header().Set("Cache-Control", toolchain.CacheControl(file, r.URL.Query().Get("v"), buildID))
	http.ServeFile(w, r, p)
}

func (s *Server) contentPublicRedirect(w http.ResponseWriter, r *http.Request) {
	shell := s.Svc.PublicShellOrigin(r.Context())
	if shell == "" {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, shell+r.URL.Path, http.StatusFound)
}

var _ = core.ErrNotFound
