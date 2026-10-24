package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

func (s *Server) rtCreateDelivery(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtApp(c)
	if err != nil {
		return err
	}
	disp := strings.ToLower(strings.TrimSpace(c.R.URL.Query().Get("disp")))
	if disp != "attachment" && disp != "inline" {
		return &core.Error{Status: 400, Msg: "disp must be attachment or inline"}
	}
	if err := s.rtAppAccess(ctx, c, a, false); err != nil {
		return err
	}
	filename := strings.TrimSpace(c.R.URL.Query().Get("filename"))
	if filename == "" {
		filename = strings.TrimSpace(c.R.Header.Get("X-Meadow-Filename"))
	}
	ct := strings.TrimSpace(c.R.Header.Get("Content-Type"))
	if ct == "" {
		ct = "application/octet-stream"
	}
	id := s.rtIdentity(c, a.WorkspaceID)
	uploadID, err := s.Svc.StageSDKDelivery(ctx, a.ID, filename, ct, c.R.Body, id)
	if err != nil {
		return err
	}
	path, exp, _, err := s.Svc.SignedDeliveryURL(ctx, a.ID, uploadID, s.Svc.Cfg.Secret, disp)
	if err != nil {
		return err
	}
	full := strings.TrimRight(s.Svc.Cfg.PublicURL, "/") + path
	return c.OK(map[string]any{"url": full, "expires_at": exp})
}

func (s *Server) rtDeliveryGet(c *Ctx) error {
	uploadID := c.Param("id")
	expStr := c.R.URL.Query().Get("exp")
	sig := c.R.URL.Query().Get("sig")
	disp := strings.ToLower(strings.TrimSpace(c.R.URL.Query().Get("disp")))
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || sig == "" || (disp != "attachment" && disp != "inline") {
		return &core.Error{Status: 400, Msg: "invalid file URL"}
	}
	data, ct, name, err := s.Svc.OpenSignedDelivery(c.R.Context(), uploadID, s.Svc.Cfg.Secret, expUnix, disp, sig)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", ct)
	c.W.Header().Set("X-Content-Type-Options", "nosniff")
	c.W.Header().Set("Cache-Control", "private, max-age=60")
	if strings.HasPrefix(ct, "application/pdf") {
		c.W.Header().Set("Content-Security-Policy", "default-src 'none'")
	} else {
		c.W.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	c.W.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=\"%s\"", disp, escapeContentFilename(name)))
	c.W.Write(data)
	return nil
}

func (s *Server) rtApp(c *Ctx) (*core.AppRef, error) {
	ctx := c.R.Context()
	a, err := s.Svc.FindApp(ctx, c.Param("app"))
	if err != nil {
		return nil, err
	}
	if c.P.Kind == "app" && c.P.AppID != a.ID {
		return nil, &core.Error{Status: 403, Msg: "app token mismatch"}
	}
	if c.P.Kind == "app" && c.P.AppWS != "" && c.P.AppWS != a.WorkspaceID {
		return nil, &core.Error{Status: 403, Msg: "workspace mismatch"}
	}
	return a, nil
}

func (s *Server) rtAppAccess(ctx context.Context, c *Ctx, a *core.AppRef, action bool) error {
	if c.P.UserID == "" {
		return nil
	}
	u, _ := s.Svc.GetUser(ctx, c.P.UserID)
	if u != nil && u.Kind == "external" {
		return nil
	}
	perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
	if err != nil {
		return err
	}
	need := rbac.AppsRead
	if action {
		need = rbac.AppsExecute
	}
	if !perms.Has(need) {
		return &core.Error{Status: 403, Msg: "missing permission " + need}
	}
	return nil
}

func escapeContentFilename(name string) string {
	name = strings.ReplaceAll(name, "\"", "'")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "\r", "")
	if name == "" {
		return "download"
	}
	return name
}
