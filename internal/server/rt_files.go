package server

import (
	"context"
	"strconv"
	"strings"

	"github.com/flutics/meadow/internal/core"
)

func (s *Server) rtUpload(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.Svc.FindApp(ctx, c.Param("app"))
	if err != nil || c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	if err := s.ensureRTApp(ctx, a); err != nil {
		return err
	}
	if err := c.R.ParseMultipartForm(16 << 20); err != nil {
		return &core.Error{Status: 400, Msg: "invalid multipart form"}
	}
	field := c.R.FormValue("field")
	actionID := c.R.FormValue("action")
	if field == "" || actionID == "" {
		return &core.Error{Status: 400, Msg: "field and action are required"}
	}
	detail, err := s.Svc.GetApp(ctx, a.WorkspaceID, a.Slug)
	if err != nil || detail.Manifest == nil {
		return &core.Error{Status: 500, Msg: "app manifest missing"}
	}
	m := detail.Manifest
	ar, err := core.FileArgSpec(m, actionID, field)
	if err != nil {
		return err
	}
	act := m.Action(actionID)
	if act == nil {
		return &core.Error{Status: 400, Msg: "unknown action"}
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	if id.Kind == "anonymous" && !act.AllowAnonymous {
		return &core.Error{Status: 403, Msg: "anonymous uploads not allowed for this action"}
	}
	if err := core.CheckTableAccess(id, m.Table(act.Table), true); err != nil {
		return err
	}
	fh, hdr, err := c.R.FormFile("file")
	if err != nil {
		return &core.Error{Status: 400, Msg: "file is required"}
	}
	defer fh.Close()
	ct := hdr.Header.Get("Content-Type")
	uploadID, err := s.Svc.StageUpload(ctx, a.ID, field, ct, fh, ar.MaxBytes, ar.MimeTypes, id)
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"id": uploadID})
}

func (s *Server) rtFileURL(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.Svc.FindApp(ctx, c.Param("app"))
	if err != nil || c.P.AppID != a.ID {
		return &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	url, exp, err := s.Svc.SignedFileURL(ctx, a.ID, c.Param("id"), s.Svc.Cfg.Secret, id)
	if err != nil {
		return err
	}
	full := strings.TrimRight(s.Svc.Cfg.PublicURL, "/") + url
	return c.OK(map[string]any{"url": full, "expires_at": exp})
}

func (s *Server) rtFileGet(c *Ctx) error {
	uploadID := c.Param("id")
	expStr := c.R.URL.Query().Get("exp")
	sig := c.R.URL.Query().Get("sig")
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || sig == "" {
		return &core.Error{Status: 400, Msg: "invalid file URL"}
	}
	data, ct, err := s.Svc.OpenSignedUpload(c.R.Context(), uploadID, s.Svc.Cfg.Secret, expUnix, sig)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", ct)
	c.W.Header().Set("Cache-Control", "private, max-age=60")
	c.W.Write(data)
	return nil
}

func (s *Server) rtIdentity(c *Ctx, wsID string) *core.Identity {
	ctx := c.R.Context()
	if c.P.UserID == "" {
		id := core.AnonymousIdentity()
		if c.P.LinkToken != "" {
			id.LinkToken = c.P.LinkToken
		}
		return id
	}
	u, err := s.Svc.GetUser(ctx, c.P.UserID)
	if err != nil {
		return core.AnonymousIdentity()
	}
	id, err := s.Svc.LoadIdentityForUser(ctx, u, wsID)
	if err != nil {
		return core.AnonymousIdentity()
	}
	return id
}

func (s *Server) ensureRTApp(ctx context.Context, a *core.AppRef) error {
	if a.Kind != "app" {
		return &core.Error{Status: 400, Msg: "not an app"}
	}
	return nil
}
