package server

func (s *Server) listOrgGrants(c *Ctx) error {
	rows, err := s.Svc.ListAccessGrants(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"grants": rows})
}

func (s *Server) putOrgGrants(c *Ctx) error {
	var in struct {
		ScopeType   string   `json:"scope_type"`
		ScopeID     *string  `json:"scope_id"`
		SubjectType string   `json:"subject_type"`
		SubjectID   string   `json:"subject_id"`
		RoleIDs     []string `json:"role_ids"`
	}
	if err := c.Bind(&in); err != nil {
		return err
	}
	if err := s.Svc.ReplaceOrgSubjectGrants(c.R.Context(), in.ScopeType, in.ScopeID, in.SubjectType, in.SubjectID, in.RoleIDs); err != nil {
		return err
	}
	rows, err := s.Svc.ListAccessGrants(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"grants": rows})
}
