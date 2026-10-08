package server

import (
	"github.com/allanbr/meadow/internal/core"
	"github.com/allanbr/meadow/internal/rbac"
)

// listConnections is readable by members; the OAuth client id is shown to admins only.
func (s *Server) listConnections(c *Ctx) error {
	cs, err := s.Svc.ListConnections(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	if !c.Perms.Has(rbac.WorkspacesUpdate) {
		for _, x := range cs {
			x.OAuthClientID = ""
		}
	}
	return c.OK(cs)
}

func (s *Server) createConnection(c *Ctx) error {
	var in core.ConnectionInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	out, err := s.Svc.CreateConnection(c.R.Context(), c.WS.ID, c.P.UserID, in)
	if err != nil {
		return err
	}
	return c.JSON(201, out)
}

func (s *Server) updateConnection(c *Ctx) error {
	var in core.ConnectionInput
	if err := c.Bind(&in); err != nil {
		return err
	}
	out, err := s.Svc.UpdateConnection(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID, in)
	if err != nil {
		return err
	}
	return c.OK(out)
}

func (s *Server) deleteConnection(c *Ctx) error {
	if err := s.Svc.DeleteConnection(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
