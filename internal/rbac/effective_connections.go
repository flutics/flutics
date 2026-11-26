package rbac

import "context"

// EffectiveForConnection unions workspace effective permissions with connection_grants when grants v2 read/write.
func EffectiveForConnection(ctx context.Context, db Querier, userID, workspaceID, connectionID string) (Set, error) {
	base, err := Effective(ctx, db, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	if !useAccessGrantsRead() {
		return base, nil
	}
	cg, err := connectionGrantsForUser(ctx, db, userID, workspaceID, connectionID)
	if err != nil {
		return nil, err
	}
	for p := range cg {
		base[p] = true
	}
	return base, nil
}

func connectionGrantsForUser(ctx context.Context, db Querier, userID, workspaceID, connectionID string) (Set, error) {
	rows, err := db.Query(ctx, `
		select distinct cg.permission
		from flutics.connection_grants cg
		join flutics.workspaces w on w.id = $2 and w.org_id = cg.org_id
		join flutics.workspace_members wm on wm.workspace_id = w.id and wm.user_id = $1
		join flutics.users u on u.id = $1 and u.status = 'active'
		where cg.connection_id = $3 and (
		  (cg.subject_type = 'user' and cg.subject_id = $1) or
		  (cg.subject_type = 'workspace' and cg.subject_id = $2) or
		  (cg.subject_type = 'org_group' and cg.subject_id in (
		     select ogm.group_id from flutics.org_group_members ogm
		     where ogm.user_id = $1 and ogm.org_id = cg.org_id))
		)`, userID, workspaceID, connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := Set{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		s[p] = true
	}
	return s, rows.Err()
}
