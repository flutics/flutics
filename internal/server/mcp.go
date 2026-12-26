package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	fluticsclient "github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/mcpserver"
	"github.com/flutics/flutics/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpClientKey struct{}
type mcpPrincipalKey struct{}
type mcpLoopbackKey struct{}

func mcpLoopbackFrom(ctx context.Context) bool {
	v, _ := ctx.Value(mcpLoopbackKey{}).(bool)
	return v
}

// mcpHTTP serves the MCP tools over Streamable HTTP at /mcp.
//
//   - Authentication is the API's: a personal access token (Authorization:
//     Bearer flt_pat_…) or a browser session (cookie + X-CSRF-Token + same
//     origin on POST). Cross-origin requests with a bearer token are allowed
//     (remote MCP clients); session cookies still require same-origin.
//   - Stateless: no MCP session is kept in memory, so any instance behind the
//     load balancer can answer any request.
//   - Each tool call goes through the full API handler in-process with the
//     caller's credentials, so route permissions, token scopes, workspace
//     binding, rate limits and RLS are exactly those of the REST API.
func (s *Server) authenticateMCP(r *http.Request) (*Principal, error) {
	return s.authenticate(r, User)
}

func (s *Server) mcpHTTP(root func() http.Handler) http.Handler {
	sdk := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		c, _ := r.Context().Value(mcpClientKey{}).(*fluticsclient.Client)
		if c == nil {
			return nil
		}
		// Tool handlers do not inherit request context values; bind the principal here.
		p, _ := r.Context().Value(mcpPrincipalKey{}).(*Principal)
		q := r.URL.Query()
		wsQuery := q.Get("workspace")
		hook := &mcpserver.ToolHook{
			Before: func(ctx context.Context, info mcpserver.CallInfo) error {
				if p == nil {
					return nil
				}
				if err := s.Svc.EnforceMCPQuota(ctx, p.UserID); err != nil {
					return err
				}
				settings, err := s.agentSettingsForMCP(ctx, p, wsQuery)
				if err != nil {
					return err
				}
				return s.spendAgentBudgetForPrincipal(ctx, p, settings)
			},
			After: func(ctx context.Context, info mcpserver.CallInfo, err error) {
				if p == nil {
					return
				}
				meta := map[string]any{"tool": info.Tool}
				if info.ClientName != "" {
					meta["client_name"] = info.ClientName
					meta["client_version"] = info.ClientVersion
				}
				if p.OAuth != nil {
					meta["client_id"] = p.OAuth.ClientID
				}
				if err != nil {
					meta["error"] = err.Error()
					s.Svc.AuditDenied(ctx, "", p.UserID, "mcp.tool", info.Tool, 500, meta)
					return
				}
				s.Svc.Audit(ctx, "", p.UserID, "", "mcp.tool", info.Tool, meta)
			},
		}
		return mcpserver.NewRemote(version.Version, c, hook, wsQuery, q.Get("tools"))
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// The SDK rejects non-loopback Host headers when the connection arrives on a
		// loopback address, which is every request behind a local reverse proxy. Every
		// request is bearer/session authenticated and cell hosts are validated by orgMiddleware.
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        maxBody}) // upload_file needs more than the SDK's 4 MiB
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.Svc.Cfg.MCPEnabled {
			writeErr(w, &core.Error{Status: 404, Msg: "MCP server is disabled (MCP_SERVER_ENABLED=false)"})
			return
		}
		// Cross-origin browser MCP clients use bearer tokens only (no session cookies).
		if o := r.Header.Get("Origin"); o != "" && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") && !s.originAllowed(r) {
			writeErr(w, &core.Error{Status: 403, Msg: "cross-origin request rejected"})
			return
		}
		p, err := s.authenticateMCP(r)
		if err != nil {
			code, desc := "", ""
			if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				if e, ok := core.AsError(err); ok && e.Status == 401 {
					code = "invalid_token"
					desc = e.Msg
				}
			}
			s.setMCPWWWAuthenticate(w, r, code, desc)
			writeErr(w, err)
			return
		}
		if s.Svc.ExternalUserID(r.Context(), p.UserID) {
			writeErr(w, &core.Error{Status: 403, Code: "forbidden", Msg: "external users cannot use MCP"})
			return
		}
		if !s.Svc.Limiter.Allow(r.Context(), "mcp:"+p.UserID, 600, time.Minute) {
			writeErr(w, &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"})
			return
		}
		fwd := http.Header{}
		for _, k := range []string{"Authorization", "Cookie", "X-Csrf-Token", "X-Forwarded-For", "X-Forwarded-Proto"} {
			if v := r.Header.Values(k); len(v) > 0 {
				fwd[k] = v
			}
		}
		if host := r.Host; host != "" {
			fwd.Set("Host", host)
		}
		if p.Kind == "session" {
			fwd.Set("Origin", s.publicBaseURL(r)) // the outer request passed the origin + CSRF checks
		}
		c := &fluticsclient.Client{URL: "http://flutics.internal", HTTP: &http.Client{Timeout: 2 * time.Minute,
			Transport: loopback{h: root(), hdr: fwd, remote: r.RemoteAddr}}}
		ctx := context.WithValue(r.Context(), mcpClientKey{}, c)
		ctx = context.WithValue(ctx, mcpPrincipalKey{}, p)
		rm := core.RequestMetaFrom(ctx)
		rm.ActorKind = "mcp"
		rm.IP = s.clientIP(r)
		rm.UserAgent = r.UserAgent()
		ctx = core.WithRequestMeta(ctx, rm)
		sdk.ServeHTTP(w, r.WithContext(ctx))
	})
}

// loopback is an http.RoundTripper that serves requests with the server's own
// handler, in-process.
type loopback struct {
	h      http.Handler
	hdr    http.Header
	remote string
}

func (l loopback) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := core.WithAgentCall(context.WithValue(req.Context(), mcpLoopbackKey{}, true))
	r := req.Clone(ctx)
	r.RequestURI = req.URL.RequestURI()
	r.RemoteAddr = l.remote
	for k, v := range l.hdr {
		r.Header[k] = v
	}
	if host := l.hdr.Get("Host"); host != "" {
		r.Host = host
	}
	if r.Body == nil {
		r.Body = http.NoBody
	}
	rec := &cappedRecorder{ResponseRecorder: httptest.NewRecorder()}
	l.h.ServeHTTP(rec, r)
	if rec.over {
		return nil, fmt.Errorf("mcp loopback response exceeds %d bytes", mcpLoopbackMax)
	}
	res := rec.Result() // Body already reads from the recorder's buffer
	res.Request = req
	return res, nil
}

// mcpLoopbackMax caps a buffered loopback response; the client reads at most
// 32 MiB anyway.
const mcpLoopbackMax = 32 << 20

// cappedRecorder stops buffering once a handler writes past mcpLoopbackMax.
type cappedRecorder struct {
	*httptest.ResponseRecorder
	over bool
}

func (c *cappedRecorder) Write(p []byte) (int, error) {
	if c.over || c.Body.Len()+len(p) > mcpLoopbackMax {
		c.over = true
		return 0, errors.New("response too large")
	}
	return c.ResponseRecorder.Write(p)
}

func (c *cappedRecorder) WriteString(s string) (int, error) { return c.Write([]byte(s)) }
