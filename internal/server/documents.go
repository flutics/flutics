package server

import (
	"encoding/json"
	"io"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// listDocuments: GET /w/{ws}/apps/{slug}/documents.
func (s *Server) listDocuments(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	if err := s.ensureAppRuntimeAccess(c, a, false); err != nil {
		return err
	}
	docs, err := s.Svc.ListDocuments(c.R.Context(), a.ID)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"documents": docs})
}

// setDocument: PUT /w/{ws}/apps/{slug}/documents/{id} with {template, query, filename}.
// Same rule as deleting: workspace admins, or the app's creator.
func (s *Server) setDocument(c *Ctx) error {
	a, err := s.appInWS(c)
	if err != nil {
		return err
	}
	if !c.Perms.Has(rbac.WorkspacesUpdate) && (a.CreatedBy == nil || *a.CreatedBy != c.P.UserID) {
		return &core.Error{Status: 403, Msg: "you can only change documents of apps you created"}
	}
	var b struct {
		Template string `json:"template"`
		Query    string `json:"query"`
		Filename string `json:"filename"`
	}
	if err := json.NewDecoder(io.LimitReader(c.R.Body, 1<<20)).Decode(&b); err != nil {
		return &core.Error{Status: 400, Msg: "invalid JSON body"}
	}
	if err := s.Svc.SetDocument(c.R.Context(), a.ID, c.Param("id"), b.Template, b.Query, b.Filename); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "app.document.set", a.Slug, map[string]any{"document": c.Param("id")})
	return c.OK(map[string]any{"ok": true})
}

// renderDocument: POST /w/{ws}/apps/{slug}/documents/{id}/render with {args}.
// The query runs as the caller, so RLS decides which rows the PDF contains.
func (s *Server) renderDocument(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil {
		return err
	}
	var id *core.Identity
	if c.P.Kind == "app" {
		if err := s.rtAppAccess(ctx, c, a, false); err != nil {
			return err
		}
		id = s.rtIdentity(c, a.WorkspaceID)
	} else {
		if err := s.ensureAppRuntimeAccess(c, a, false); err != nil {
			return err
		}
		if id, err = s.runtimeIdentity(c, c.WS.ID); err != nil {
			return err
		}
	}
	who := c.P.UserID
	if who == "" { // anonymous visitors of a public app are limited per client IP, like rtCall
		who = "anon:" + s.clientIP(c.R)
	}
	if !s.Svc.Limiter.Allow(ctx, "doc:"+who+":"+a.ID, 30, time.Minute) {
		return &core.Error{Status: 429, Code: "rate_limited", Msg: "rate limit exceeded"}
	}
	args, err := c.args()
	if err != nil {
		return err
	}
	path, exp, filename, err := s.Svc.RenderDocument(ctx, a.ID, c.Param("id"), args, id)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"url": s.Svc.PublicShellOrigin(ctx) + path, "expires_at": exp, "filename": filename})
}
