package server

import (
	"io"
	"net/http"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
)

func workspaceBrandingView(ws *core.Workspace, b core.WorkspaceBranding, inst core.InstanceBranding) map[string]any {
	icon := b.IconURL
	if icon == "" && b.IconKey != "" {
		icon = "/api/v1/public/workspaces/" + ws.Slug + "/branding/icon"
	}
	logo := inst.LogoURL
	if logo == "" && inst.LogoKey != "" {
		logo = "/api/v1/public/branding/logo"
	}
	favicon := inst.FaviconURL
	if favicon == "" && inst.FaviconKey != "" {
		favicon = "/api/v1/public/branding/favicon"
	}
	return map[string]any{
		"icon_url":           icon,
		"accent_color":       b.AccentColor,
		"company_name":       inst.DisplayCompany(),
		"logo_url":           logo,
		"primary_color":      inst.ResolvedPrimary(false),
		"primary_color_dark": inst.PrimaryColorDark,
		"favicon_url":        favicon,
		// back-compat for older clients
		"brand_name": inst.DisplayCompany(),
	}
}

func instanceBrandingView(b core.InstanceBranding) map[string]any {
	logo := b.LogoURL
	if logo == "" && b.LogoKey != "" {
		logo = "/api/v1/public/branding/logo"
	}
	favicon := b.FaviconURL
	if favicon == "" && b.FaviconKey != "" {
		favicon = "/api/v1/public/branding/favicon"
	}
	return map[string]any{
		"company_name":       b.DisplayCompany(),
		"logo_url":           logo,
		"favicon_url":        favicon,
		"primary_color":      b.ResolvedPrimary(false),
		"primary_color_dark": b.PrimaryColorDark,
	}
}

func (s *Server) getWorkspaceBranding(c *Ctx) error {
	b, err := s.Svc.GetWorkspaceBranding(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	inst, err := s.Svc.GetInstanceBranding(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(workspaceBrandingView(c.WS, b, inst))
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
	inst, _ := s.Svc.GetInstanceBranding(c.R.Context())
	return c.OK(workspaceBrandingView(c.WS, b, inst))
}

func (s *Server) uploadBrandingAsset(c *Ctx) error {
	kind := c.Param("kind")
	if kind != "icon" && kind != "logo" {
		return &core.Error{Status: 400, Msg: "kind must be icon"}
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
	b, err := s.Svc.PutBrandingAsset(c.R.Context(), c.WS.ID, c.P.UserID, "", "icon", data, ct)
	if err != nil {
		return err
	}
	inst, _ := s.Svc.GetInstanceBranding(c.R.Context())
	return c.OK(workspaceBrandingView(c.WS, b, inst))
}

func (s *Server) publicWorkspaceBranding(c *Ctx) error {
	slug := c.Param("slug")
	w, b, err := s.Svc.GetPublicWorkspaceBranding(c.R.Context(), slug)
	if err != nil {
		return err
	}
	inst, err := s.Svc.GetInstanceBranding(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(workspaceBrandingView(w, b, inst))
}

func (s *Server) publicBrandingAsset(c *Ctx) error {
	slug := c.Param("slug")
	kind := c.Param("kind")
	if kind == "logo" {
		kind = "icon"
	}
	if kind != "icon" && kind != "favicon" {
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

func (s *Server) publicInstanceBranding(c *Ctx) error {
	b, err := s.Svc.GetPublicInstanceBranding(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(instanceBrandingView(b))
}

func (s *Server) publicInstanceBrandingAsset(c *Ctx) error {
	kind := c.Param("kind")
	if kind != "logo" && kind != "favicon" {
		return &core.Error{Status: 404, Msg: "not found"}
	}
	data, ct, err := s.Svc.GetInstanceBrandingAsset(c.R.Context(), kind)
	if err != nil {
		return err
	}
	c.W.Header().Set("Content-Type", ct)
	c.W.Header().Set("Cache-Control", "public, max-age=3600")
	c.W.WriteHeader(http.StatusOK)
	_, err = c.W.Write(data)
	return err
}

func (s *Server) getInstanceBranding(c *Ctx) error {
	b, err := s.Svc.GetInstanceBranding(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(instanceBrandingView(b))
}

func (s *Server) putInstanceBranding(c *Ctx) error {
	var in core.InstanceBranding
	if err := c.Bind(&in); err != nil {
		return err
	}
	b, err := s.Svc.UpdateInstanceBranding(c.R.Context(), c.P.UserID, in)
	if err != nil {
		return err
	}
	return c.OK(instanceBrandingView(b))
}

func (s *Server) uploadInstanceBrandingAsset(c *Ctx) error {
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
	b, err := s.Svc.PutInstanceBrandingAsset(c.R.Context(), c.P.UserID, kind, data, ct)
	if err != nil {
		return err
	}
	return c.OK(instanceBrandingView(b))
}

func (s *Server) listAdminWorkspaces(c *Ctx) error {
	rows, err := s.Svc.DB.Query(c.R.Context(), `select id::text, slug, name from meadow.workspaces order by name`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.Slug, &it.Name); err != nil {
			return err
		}
		items = append(items, it)
	}
	return c.OK(map[string]any{"items": items})
}
