package server

import (
	"github.com/meadow-platform/meadow/internal/manifest"
)

func (s *Server) getWorkspaceQueryLimits(c *Ctx) error {
	if err := c.Need("workspaces:update"); err != nil {
		return err
	}
	lim, err := s.Svc.GetWorkspaceQueryLimits(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	if lim == nil {
		lim = &manifest.Limits{}
	}
	return c.OK(lim)
}

func (s *Server) putWorkspaceQueryLimits(c *Ctx) error {
	if err := c.Need("workspaces:update"); err != nil {
		return err
	}
	var in manifest.Limits
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.SetWorkspaceQueryLimits(c.R.Context(), c.WS.ID, in); err != nil {
		return err
	}
	s.Svc.Audit(c.R.Context(), c.WS.ID, c.P.UserID, "", "workspace.query_limits.update", c.WS.Slug, nil)
	return c.OK(in)
}
