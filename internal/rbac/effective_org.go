package rbac

import (
	"context"

	"github.com/flutics/flutics/internal/org"
)

// EffectiveOrg unions workspace RBAC permissions for the user across every
// workspace in the request org. ponytail: org grants land in a later PR; until
// then org routes use this aggregate.
func EffectiveOrg(ctx context.Context, db Querier, userID string) (Set, error) {
	oid, ok := org.FromContext(ctx)
	if !ok || oid == (org.ID{}) {
		return nil, nil
	}
	if useAccessGrantsRead() {
		return effectiveOrgFromAccessGrants(ctx, db, userID, oid.String())
	}
	rows, err := db.Query(ctx, `
		select distinct rp.permission
		from flutics.workspace_members wm
		join flutics.workspaces w on w.id = wm.workspace_id and w.org_id = $2
		join flutics.role_bindings rb on rb.workspace_id = wm.workspace_id
		join flutics.role_permissions rp on rp.role_id = rb.role_id
		join flutics.users u on u.id = $1 and u.status = 'active'
		where wm.user_id = $1 and (
		  (rb.subject_type = 'user' and rb.subject_id = $1) or
		  (rb.subject_type = 'group' and rb.subject_id in (
		     select gm.group_id from flutics.group_members gm join flutics.groups g on g.id = gm.group_id
		     where gm.user_id = $1 and g.workspace_id = wm.workspace_id))
		)`, userID, oid.String())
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
