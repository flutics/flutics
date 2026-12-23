package core

import (
	"context"
	"sort"

	"github.com/jackc/pgx/v5"
)

// lockWorkspaceAndCountOwners serializes workspace membership/role changes and
// returns how many active members currently hold the Owner role (direct or via group).
func (s *Service) lockWorkspaceAndCountOwners(ctx context.Context, tx pgx.Tx, wsID string) (int, error) {
	if _, err := tx.Exec(ctx, `select id from flutics.workspaces where id = $1 for update`, wsID); err != nil {
		return 0, err
	}
	return s.countActiveWorkspaceOwners(ctx, tx, wsID)
}

// guardWorkspaceOwners refuses a change that would leave a workspace that had an
// owner with none. Call after the mutation, with ownersBefore from lockWorkspaceAndCountOwners.
func (s *Service) guardWorkspaceOwners(ctx context.Context, tx pgx.Tx, wsID string, ownersBefore int) error {
	if ownersBefore <= 0 {
		return nil
	}
	after, err := s.countActiveWorkspaceOwners(ctx, tx, wsID)
	if err != nil {
		return err
	}
	if after == 0 {
		return errf(409, "a workspace must keep at least one owner")
	}
	return nil
}

// ownerRoleID reads the built-in Owner role inside the caller's transaction and
// returns lookup errors, so a failed lookup refuses the change instead of disabling the guard.
func ownerRoleID(ctx context.Context, tx pgx.Tx) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `select id::text from flutics.roles where workspace_id is null and builtin and lower(name) = 'owner'`).Scan(&id)
	return id, err
}

func (s *Service) countActiveWorkspaceOwners(ctx context.Context, q pgx.Tx, wsID string) (int, error) {
	ownerRole, err := ownerRoleID(ctx, q)
	if err != nil {
		return 0, err
	}
	var n int
	if s.Cfg.ReadAccessGrants() {
		err = q.QueryRow(ctx, `
			select count(distinct wm.user_id)
			from flutics.workspace_members wm
			join flutics.users u on u.id = wm.user_id and u.status = 'active'
			where wm.workspace_id = $1
			and exists (
			  select 1 from flutics.access_grants ag
			  where ag.scope_type = 'workspace' and ag.scope_id = $1 and ag.role_id = $2
			  and (
			    (ag.subject_type = 'user' and ag.subject_id = wm.user_id) or
			    (ag.subject_type = 'group' and ag.subject_id in (
			      select gm.group_id from flutics.group_members gm
			      join flutics.groups g on g.id = gm.group_id
			      where gm.user_id = wm.user_id and g.workspace_id = $1
			    )) or
			    (ag.subject_type = 'org_group' and ag.subject_id in (
			      select ogm.group_id from flutics.org_group_members ogm where ogm.user_id = wm.user_id
			    ))
			  )
			)`, wsID, ownerRole).Scan(&n)
	} else {
		err = q.QueryRow(ctx, `
			select count(distinct wm.user_id)
			from flutics.workspace_members wm
			join flutics.users u on u.id = wm.user_id and u.status = 'active'
			where wm.workspace_id = $1
			and exists (
			  select 1 from flutics.role_bindings rb
			  where rb.workspace_id = $1 and rb.role_id = $2
			  and (
			    (rb.subject_type = 'user' and rb.subject_id = wm.user_id) or
			    (rb.subject_type = 'group' and rb.subject_id in (
			      select gm.group_id from flutics.group_members gm
			      join flutics.groups g on g.id = gm.group_id
			      where gm.user_id = wm.user_id and g.workspace_id = $1
			    ))
			  )
			)`, wsID, ownerRole).Scan(&n)
	}
	return n, err
}

func (s *Service) workspacesWhereUserIsActiveOwner(ctx context.Context, q pgx.Tx, userID string) ([]string, error) {
	ownerRole, err := ownerRoleID(ctx, q)
	if err != nil {
		return nil, err
	}
	var rows pgx.Rows
	if s.Cfg.ReadAccessGrants() {
		rows, err = q.Query(ctx, `
			select distinct wm.workspace_id::text
			from flutics.workspace_members wm
			join flutics.users u on u.id = wm.user_id and u.status = 'active'
			where wm.user_id = $1
			and exists (
			  select 1 from flutics.access_grants ag
			  where ag.scope_type = 'workspace' and ag.scope_id = wm.workspace_id and ag.role_id = $2
			  and (
			    (ag.subject_type = 'user' and ag.subject_id = wm.user_id) or
			    (ag.subject_type = 'group' and ag.subject_id in (
			      select gm.group_id from flutics.group_members gm
			      join flutics.groups g on g.id = gm.group_id
			      where gm.user_id = wm.user_id and g.workspace_id = wm.workspace_id
			    )) or
			    (ag.subject_type = 'org_group' and ag.subject_id in (
			      select ogm.group_id from flutics.org_group_members ogm where ogm.user_id = wm.user_id
			    ))
			  )
			)`, userID, ownerRole)
	} else {
		rows, err = q.Query(ctx, `
			select distinct wm.workspace_id::text
			from flutics.workspace_members wm
			join flutics.users u on u.id = wm.user_id and u.status = 'active'
			where wm.user_id = $1
			and exists (
			  select 1 from flutics.role_bindings rb
			  where rb.workspace_id = wm.workspace_id and rb.role_id = $2
			  and (
			    (rb.subject_type = 'user' and rb.subject_id = wm.user_id) or
			    (rb.subject_type = 'group' and rb.subject_id in (
			      select gm.group_id from flutics.group_members gm
			      join flutics.groups g on g.id = gm.group_id
			      where gm.user_id = wm.user_id and g.workspace_id = wm.workspace_id
			    ))
			  )
			)`, userID, ownerRole)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func (s *Service) suspendUserInTx(ctx context.Context, tx pgx.Tx, userID string) error {
	wsIDs, err := s.workspacesWhereUserIsActiveOwner(ctx, tx, userID)
	if err != nil {
		return err
	}
	ownersBefore := make(map[string]int, len(wsIDs))
	for _, wsID := range wsIDs {
		n, err := s.lockWorkspaceAndCountOwners(ctx, tx, wsID)
		if err != nil {
			return err
		}
		ownersBefore[wsID] = n
	}
	if _, err := tx.Exec(ctx, `update flutics.users set status = 'suspended', directory_suspended = false where id = $1`, userID); err != nil {
		return err
	}
	for _, wsID := range wsIDs {
		if err := s.guardWorkspaceOwners(ctx, tx, wsID, ownersBefore[wsID]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) revokeWorkspaceMemberTokens(ctx context.Context, tx pgx.Tx, wsID, userID string) error {
	if _, err := tx.Exec(ctx, `update flutics.api_tokens set revoked_at = now()
		where user_id = $2 and workspace_id = $1 and kind = 'personal' and revoked_at is null`, wsID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.oauth_grants set revoked_at = now()
		where user_id = $2 and workspace_id = $1 and revoked_at is null`, wsID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.oauth_access_tokens set revoked_at = now()
		where user_id = $2 and workspace_id = $1 and revoked_at is null`, wsID, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `update flutics.oauth_refresh_tokens set revoked_at = now()
		where user_id = $2 and workspace_id = $1 and revoked_at is null`, wsID, userID)
	return err
}
