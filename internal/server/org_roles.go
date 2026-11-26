package server

func (s *Server) listOrgRoles(c *Ctx) error {
	rs, err := s.Svc.ListOrgRoles(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(rs)
}

func (s *Server) createOrgRole(c *Ctx) error {
	var in struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.permsWithin(c, in.Permissions); err != nil {
		return err
	}
	r, err := s.Svc.CreateOrgRole(c.R.Context(), in.Name, in.Description, in.Permissions)
	if err != nil {
		return err
	}
	return c.JSON(201, r)
}

func (s *Server) updateOrgRole(c *Ctx) error {
	var in struct {
		Name        *string  `json:"name"`
		Description *string  `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if in.Permissions != nil {
		if err := s.permsWithin(c, in.Permissions); err != nil {
			return err
		}
	}
	r, err := s.Svc.UpdateOrgRole(c.R.Context(), c.Param("id"), in.Name, in.Description, in.Permissions)
	if err != nil {
		return err
	}
	return c.OK(r)
}

func (s *Server) deleteOrgRole(c *Ctx) error {
	if err := s.Svc.DeleteOrgRole(c.R.Context(), c.Param("id")); err != nil {
		return err
	}
	c.W.WriteHeader(204)
	return nil
}
