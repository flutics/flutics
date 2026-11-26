package server

// listConnections is readable by members; full detail is for workspace admins only.
func (s *Server) listConnections(c *Ctx) error {
	cs, err := s.Svc.ListConnections(c.R.Context(), c.WS.ID)
	if err != nil {
		return err
	}
	cs = s.Svc.FilterConnectionsByView(c.R.Context(), c.P.UserID, c.WS.ID, cs)
	return c.OK(connectionsForCaller(c, cs))
}

func (s *Server) disableWorkspaceConnection(c *Ctx) error {
	if err := s.Svc.DisableWorkspaceConnection(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) testWorkspaceConnection(c *Ctx) error {
	out, err := s.Svc.TestWorkspaceSnowflakeConnection(c.R.Context(), c.WS.ID, c.Param("id"), c.P.UserID)
	if err != nil {
		return err
	}
	return c.OK(out)
}
