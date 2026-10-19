package server

import (
	"io"
	"net/http"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
)

func brandingView(ws *core.Workspace, b core.WorkspaceBranding) map[string]any {
	logo := b.LogoURL
	if logo == "" && b.LogoKey != "" {
		logo = "/api/v1/public/workspaces/" + ws.Slug + "/branding/logo"
	}
	favicon := b.FaviconURL
	if favicon == "" && b.FaviconKey != "" {
		favicon = "/api/v1/public/workspaces/" + ws.Slug + "/branding/favicon"
	}
	return map[string]any{
		"brand_name":    b.DisplayName(ws.Name),
		"logo_url":      logo,
		"primary_color": b.PrimaryColor,
		"favicon_url":   favicon,
	}
}

func (s *Server) getWorkspaceBranding(c *Ctx) error {
	b, err := s.Svc.GetWorkspaceBranding(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(brandingView(c.WS, b))
}

func (s *Server) putWorkspaceBranding(c *Ctx) error {
	var in core.WorkspaceBranding
	if err := c.Bind(&in); err != nil {
		return err
	}
	b, err := s.Svc.UpdateWorkspaceBranding(c.R.Context(), c.WS.ID, c.P.UserID, "", in)
	if err != nil {
		return err
	}
	return c.OK(brandingView(c.WS, b))
}

func (s *Server) uploadBrandingAsset(c *Ctx) error {
	kind := c.Param("kind")
	if kind != "logo" && kind != "favicon" {
		return &core.Error{Status: 400, Msg: "kind must be logo or favicon"}
	}
	r := c.R
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		return &core.Error{Status: 400, Msg: "expected multipart form with file field"}
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return &core.Error{Status: 400, Msg: "file is required"}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 2<<20+1))
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return &core.Error{Status: 400, Msg: "file must be at most 2 MiB"}
	}
	ct := hdr.Header.Get("Content-Type")
	b, err := s.Svc.PutBrandingAsset(c.R.Context(), c.WS.ID, c.P.UserID, "", kind, data, ct)
	if err != nil {
		return err
	}
	return c.OK(brandingView(c.WS, b))
}

func (s *Server) publicWorkspaceBranding(c *Ctx) error {
	slug := c.Param("slug")
	w, b, err := s.Svc.GetPublicWorkspaceBranding(c.R.Context(), slug)
	if err != nil {
		return err
	}
	return c.OK(brandingView(w, b))
}

func (s *Server) publicBrandingAsset(c *Ctx) error {
	slug := c.Param("slug")
	kind := c.Param("kind")
	if kind != "logo" && kind != "favicon" {
		return &core.Error{Status: 404, Msg: "not found"}
	}
	w, _, err := s.Svc.GetPublicWorkspaceBranding(c.R.Context(), slug)
	if err != nil {
		return err
	}
	data, ct, err := s.Svc.GetBrandingAsset(c.R.Context(), w.ID, kind)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", ct)
	c.W.Header().Set("Cache-Control", "public, max-age=3600")
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(data)
	return err
}
