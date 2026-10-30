package server

func (s *Server) listInstanceAdmins(c *Ctx) error {
	items, err := s.Svc.ListInstanceAdmins(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"items": items})
}

func (s *Server) grantInstanceAdmin(c *Ctx) error {
	var body struct {
		UserID string `json:"user_id"`
	}
	if err := c.Bind(&body); err != nil {
		return err
	}
	if err := s.Svc.GrantInstanceAdmin(c.R.Context(), body.UserID, c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}

func (s *Server) revokeInstanceAdmin(c *Ctx) error {
	if err := s.Svc.RevokeInstanceAdmin(c.R.Context(), c.Param("user_id"), c.P.UserID); err != nil {
		return err
	}
	return c.OK(map[string]any{"ok": true})
}
