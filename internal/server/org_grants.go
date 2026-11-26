package server

import (
	"github.com/flutics/flutics/internal/core"
)

func (s *Server) listOrgGrants(c *Ctx) error {
	rows, err := s.Svc.ListAccessGrants(c.R.Context())
	if err != nil {
		return err
	}
	return c.OK(map[string]any{"grants": rows})
}

// checkAssignableGrantRoles prevents assigning roles whose permissions exceed the caller's org union.
func (s *Server) checkAssignableGrantRoles(c *Ctx, scopeType string, scopeID *string, roleIDs []string) error {
	if len(roleIDs) == 0 {
		return nil
	}
	ctx := c.R.Context()
	permByRole := map[string][]string{}
	switch scopeType {
	case "org":
		rs, err := s.Svc.ListOrgRoles(ctx)
		if err != nil {
			return err
		}
		for _, r := range rs {
			permByRole[r.ID] = r.Permissions
		}
	default:
		wsID := ""
		if scopeType == "workspace" && scopeID != nil {
			wsID = *scopeID
		} else if scopeType == "folder" && scopeID != nil {
			if err := s.Svc.DB.QueryRow(ctx, `select workspace_id::text from flutics.folders where id = $1`, *scopeID).Scan(&wsID); err != nil {
				return core.ErrNotFound
			}
		}
		if wsID == "" {
			return &core.Error{Status: 400, Msg: "invalid scope"}
		}
		rs, err := s.Svc.ListRoles(ctx, wsID)
		if err != nil {
			return err
		}
		for _, r := range rs {
			permByRole[r.ID] = r.Permissions
		}
	}
	for _, id := range roleIDs {
		perms := permByRole[id]
		if perms == nil {
			return &core.Error{Status: 400, Msg: "unknown role " + id}
		}
		for _, p := range perms {
			if !c.Perms.Has(p) {
				return &core.Error{Status: 403, Msg: "you cannot assign that role"}
			}
		}
	}
	return nil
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
	if err := s.checkAssignableGrantRoles(c, in.ScopeType, in.ScopeID, in.RoleIDs); err != nil {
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
