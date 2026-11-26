package core

import "context"

// AccessGrantRow is a read-only view of one access_grants row.
type AccessGrantRow struct {
	ID          string  `json:"id"`
	ScopeType   string  `json:"scope_type"`
	ScopeID     *string `json:"scope_id,omitempty"`
	SubjectType string  `json:"subject_type"`
	SubjectID   string  `json:"subject_id"`
	RoleID      string  `json:"role_id"`
	RoleName    string  `json:"role_name"`
}

// ListAccessGrants lists grants for the request org (RLS).
func (s *Service) ListAccessGrants(ctx context.Context) ([]AccessGrantRow, error) {
	rows, err := s.DB.Query(ctx, `
		select ag.id::text, ag.scope_type, ag.scope_id::text, ag.subject_type, ag.subject_id::text,
		       ag.role_id::text, r.name
		from flutics.access_grants ag
		join flutics.roles r on r.id = ag.role_id
		order by ag.scope_type, ag.scope_id nulls first, ag.subject_type, r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccessGrantRow{}
	for rows.Next() {
		var g AccessGrantRow
		var scopeID *string
		if err := rows.Scan(&g.ID, &g.ScopeType, &scopeID, &g.SubjectType, &g.SubjectID, &g.RoleID, &g.RoleName); err != nil {
			return nil, err
		}
		g.ScopeID = scopeID
		out = append(out, g)
	}
	return out, rows.Err()
}
