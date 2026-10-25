package server

import (
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

func (s *Server) getAllowlists(c *Ctx) error {
	if err := c.Need(rbac.WorkspacesUpdate); err != nil {
		return err
	}
	page, err := s.Svc.AllowlistPage(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	return c.OK(page)
}

func (s *Server) putWorkspaceAllowlist(c *Ctx) error {
	if err := c.Need(rbac.WorkspacesUpdate); err != nil {
		return err
	}
	var in struct {
		Entries []string `json:"entries"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Entries == nil {
		return &core.Error{Status: 400, Msg: "entries is required"}
	}
	if err := s.Svc.ReplaceAllowlist(c.R.Context(), c.Param("kind"), "workspace", "", c.WS.ID, c.P.UserID, in.Entries); err != nil {
		return err
	}
	return s.getAllowlists(c)
}

func (s *Server) putAdminAllowlist(c *Ctx) error {
	var in struct {
		Scope   string   `json:"scope"`
		Org     string   `json:"org"`
		Entries []string `json:"entries"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Entries == nil {
		return &core.Error{Status: 400, Msg: "entries is required"}
	}
	orgID := ""
	switch in.Scope {
	case "instance":
	case "org":
		id, err := s.Svc.OrgIDBySlug(c.R.Context(), in.Org)
		if err != nil {
			return err
		}
		orgID = id
	default:
		return &core.Error{Status: 400, Msg: "scope must be instance or org"}
	}
	if err := s.Svc.ReplaceAllowlist(c.R.Context(), c.Param("kind"), in.Scope, orgID, "", c.P.UserID, in.Entries); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
