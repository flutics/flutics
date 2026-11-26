package rbac

import "context"

func effectiveFromAccessGrants(ctx context.Context, db Querier, userID, workspaceID string) (Set, error) {
	return effectiveFromAccessGrantsScoped(ctx, db, userID, workspaceID, nil)
}

// effectiveFromAccessGrantsScoped resolves grants at org, workspace, and optional folder ancestor scopes.
func effectiveFromAccessGrantsScoped(ctx context.Context, db Querier, userID, workspaceID string, folderID *string) (Set, error) {
	rows, err := db.Query(ctx, `
		select distinct rp.permission
		from flutics.access_grants ag
		join flutics.role_permissions rp on rp.role_id = ag.role_id
		join flutics.workspace_members wm on wm.workspace_id = $2 and wm.user_id = $1
		join flutics.users u on u.id = $1 and u.status = 'active'
		join flutics.workspaces w on w.id = $2 and w.org_id = ag.org_id
		where (
		  (ag.scope_type = 'workspace' and ag.scope_id = $2) or
		  (ag.scope_type = 'org' and ag.scope_id is null) or
		  ($3::uuid is not null and ag.scope_type = 'folder' and ag.scope_id in (
		     with recursive anc(id) as (
		       select $3::uuid
		       union all
		       select f.parent_id from flutics.folders f
		       join anc on f.id = anc.id
		       where f.parent_id is not null
		     ) select id from anc
		  ))
		) and (
		  (ag.subject_type = 'user' and ag.subject_id = $1) or
		  (ag.subject_type = 'group' and ag.subject_id in (
		     select gm.group_id from flutics.group_members gm
		     join flutics.groups g on g.id = gm.group_id
		     where gm.user_id = $1 and g.workspace_id = $2)) or
		  (ag.subject_type = 'org_group' and ag.subject_id in (
		     select ogm.group_id from flutics.org_group_members ogm
		     where ogm.user_id = $1 and ogm.org_id = ag.org_id))
		)`, userID, workspaceID, folderID)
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

func effectiveOrgFromAccessGrants(ctx context.Context, db Querier, userID, orgID string) (Set, error) {
	rows, err := db.Query(ctx, `
		select distinct rp.permission
		from flutics.access_grants ag
		join flutics.role_permissions rp on rp.role_id = ag.role_id
		join flutics.users u on u.id = $1 and u.status = 'active' and u.org_id = $2
		where ag.org_id = $2 and (
		  ag.scope_type = 'org' and ag.scope_id is null
		  or ag.scope_type = 'workspace' and ag.scope_id in (
		     select wm.workspace_id from flutics.workspace_members wm
		     join flutics.workspaces w on w.id = wm.workspace_id and w.org_id = $2
		     where wm.user_id = $1)
		) and (
		  (ag.subject_type = 'user' and ag.subject_id = $1) or
		  (ag.subject_type = 'group' and ag.scope_type = 'workspace' and ag.subject_id in (
		     select gm.group_id from flutics.group_members gm
		     join flutics.groups g on g.id = gm.group_id
		     where gm.user_id = $1 and g.workspace_id = ag.scope_id)) or
		  (ag.subject_type = 'org_group' and ag.subject_id in (
		     select ogm.group_id from flutics.org_group_members ogm
		     where ogm.user_id = $1 and ogm.org_id = $2))
		)`, userID, orgID)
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
