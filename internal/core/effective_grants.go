package core

import "context"

// EffectiveGrantRow is one access grant that applies to a user, directly or via a group.
type EffectiveGrantRow struct {
	UserID    string  `json:"user_id"`
	ScopeType string  `json:"scope_type"`
	ScopeID   *string `json:"scope_id,omitempty"`
	RoleID    string  `json:"role_id"`
	RoleName  string  `json:"role_name"`
	// Via is "user", "group" or "org_group"; ViaID is the group id for the latter two.
	Via   string  `json:"via"`
	ViaID *string `json:"via_id,omitempty"`
}

// ListEffectiveGrants expands access_grants to per-user rows for the request org (RLS):
// direct user grants plus grants held through workspace or org group membership.
func (s *Service) ListEffectiveGrants(ctx context.Context) ([]EffectiveGrantRow, error) {
	rows, err := s.DB.Query(ctx, `
		select e.user_id, e.scope_type, e.scope_id, r.id::text, r.name, e.via, e.via_id
		from (
			select ag.subject_id::text as user_id, ag.scope_type, ag.scope_id::text as scope_id, ag.role_id,
			       'user' as via, null::text as via_id
			from flutics.access_grants ag where ag.subject_type = 'user'
			union all
			select gm.user_id::text, ag.scope_type, ag.scope_id::text, ag.role_id, 'group', ag.subject_id::text
			from flutics.access_grants ag
			join flutics.group_members gm on gm.group_id = ag.subject_id
			where ag.subject_type = 'group'
			union all
			select ogm.user_id::text, ag.scope_type, ag.scope_id::text, ag.role_id, 'org_group', ag.subject_id::text
			from flutics.access_grants ag
			join flutics.org_group_members ogm on ogm.group_id = ag.subject_id
			where ag.subject_type = 'org_group'
		) e join flutics.roles r on r.id = e.role_id
		order by e.user_id, e.scope_type, e.scope_id nulls first, r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EffectiveGrantRow{}
	for rows.Next() {
		var g EffectiveGrantRow
		if err := rows.Scan(&g.UserID, &g.ScopeType, &g.ScopeID, &g.RoleID, &g.RoleName, &g.Via, &g.ViaID); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
