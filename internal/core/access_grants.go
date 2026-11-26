package core

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type grantDB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// workspaceUserRoleBindingExists checks a user/role pair at workspace scope.
func (s *Service) workspaceUserRoleBindingExists(ctx context.Context, q grantDB, wsID, userID, roleID string) (bool, error) {
	if s.Cfg.WriteAccessGrantsOnly() {
		var ok bool
		err := q.QueryRow(ctx, `select exists(
			select 1 from flutics.access_grants
			where scope_type = 'workspace' and scope_id = $1
			  and subject_type = 'user' and subject_id = $2 and role_id = $3)`,
			wsID, userID, roleID).Scan(&ok)
		return ok, err
	}
	var ok bool
	err := q.QueryRow(ctx, `select exists(select 1 from flutics.role_bindings
		where workspace_id = $1 and subject_type = 'user' and subject_id = $2 and role_id = $3)`,
		wsID, userID, roleID).Scan(&ok)
	return ok, err
}

// workspaceUserHasRoleGrant is true if the user has any workspace-scoped grant.
func (s *Service) workspaceUserHasRoleGrant(ctx context.Context, q grantDB, wsID, userID string) (bool, error) {
	if s.Cfg.WriteAccessGrantsOnly() {
		var ok bool
		err := q.QueryRow(ctx, `select exists(
			select 1 from flutics.access_grants
			where scope_type = 'workspace' and scope_id = $1
			  and subject_type = 'user' and subject_id = $2)`,
			wsID, userID).Scan(&ok)
		return ok, err
	}
	var ok bool
	err := q.QueryRow(ctx, `select exists(select 1 from flutics.role_bindings
		where workspace_id = $1 and subject_type = 'user' and subject_id = $2)`,
		wsID, userID).Scan(&ok)
	return ok, err
}

// MirrorWorkspaceRoleBinding inserts one access_grants row (bootstrap and dual-write).
func (s *Service) MirrorWorkspaceRoleBinding(ctx context.Context, q grantDB, wsID, subjectType, subjectID, roleID string) error {
	return s.mirrorWorkspaceRoleBinding(ctx, q, wsID, subjectType, subjectID, roleID)
}

// mirrorWorkspaceRoleBinding inserts one access_grants row for a workspace binding (dual-write).
func (s *Service) mirrorWorkspaceRoleBinding(ctx context.Context, q grantDB, wsID, subjectType, subjectID, roleID string) error {
	if !s.Cfg.DualWriteAccessGrants() {
		return nil
	}
	var orgID string
	if err := q.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, wsID).Scan(&orgID); err != nil {
		return err
	}
	grantSubjectType := subjectType
	grantSubjectID := subjectID
	if subjectType == "group" {
		if ogID, ok, err := s.orgGroupIDForWorkspaceGroup(ctx, q, orgID, subjectID); err != nil {
			return err
		} else if ok {
			grantSubjectType = "org_group"
			grantSubjectID = ogID
		}
	}
	_, err := q.Exec(ctx, `insert into flutics.access_grants
		(org_id, scope_type, scope_id, subject_type, subject_id, role_id)
		values ($1, 'workspace', $2, $3, $4, $5)
		on conflict do nothing`,
		orgID, wsID, grantSubjectType, grantSubjectID, roleID)
	return err
}

// deleteWorkspaceRoleBindingGrant removes the mirrored access_grants row for one binding.
func (s *Service) deleteWorkspaceRoleBindingGrant(ctx context.Context, q grantDB, wsID, subjectType, subjectID, roleID string) error {
	if !s.Cfg.DualWriteAccessGrants() {
		return nil
	}
	var orgID string
	if err := q.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, wsID).Scan(&orgID); err != nil {
		return err
	}
	grantSubjectType := subjectType
	grantSubjectID := subjectID
	if subjectType == "group" {
		if ogID, ok, err := s.orgGroupIDForWorkspaceGroup(ctx, q, orgID, subjectID); err != nil {
			return err
		} else if ok {
			grantSubjectType = "org_group"
			grantSubjectID = ogID
		}
	}
	_, err := q.Exec(ctx, `delete from flutics.access_grants
		where org_id = $1 and scope_type = 'workspace' and scope_id = $2
		  and subject_type = $3 and subject_id = $4 and role_id = $5`,
		orgID, wsID, grantSubjectType, grantSubjectID, roleID)
	return err
}

// purgeWorkspaceSubjectAccessGrants removes all workspace-scoped grants for one user or group subject,
// including mirrored org_group rows for directory-linked workspace groups.
func (s *Service) purgeWorkspaceSubjectAccessGrants(ctx context.Context, q grantDB, wsID, subjectType, subjectID string) error {
	var orgID string
	if err := q.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, wsID).Scan(&orgID); err != nil {
		return err
	}
	if subjectType == "user" {
		_, err := q.Exec(ctx, `delete from flutics.access_grants
			where org_id = $1 and scope_type = 'workspace' and scope_id = $2
			  and subject_type = 'user' and subject_id = $3`,
			orgID, wsID, subjectID)
		return err
	}
	if subjectType == "group" {
		if ogID, ok, err := s.orgGroupIDForWorkspaceGroup(ctx, q, orgID, subjectID); err != nil {
			return err
		} else if ok {
			_, err := q.Exec(ctx, `delete from flutics.access_grants
				where org_id = $1 and scope_type = 'workspace' and scope_id = $2
				  and ((subject_type = 'group' and subject_id = $3) or (subject_type = 'org_group' and subject_id = $4))`,
				orgID, wsID, subjectID, ogID)
			return err
		}
		_, err := q.Exec(ctx, `delete from flutics.access_grants
			where org_id = $1 and scope_type = 'workspace' and scope_id = $2
			  and subject_type = 'group' and subject_id = $3`,
			orgID, wsID, subjectID)
		return err
	}
	return nil
}

// deleteWorkspaceSubjectAccessGrants drops mirrored grants for one subject at workspace scope.
func (s *Service) deleteWorkspaceSubjectAccessGrants(ctx context.Context, q grantDB, wsID, subjectType, subjectID string) error {
	if !s.Cfg.DualWriteAccessGrants() {
		return nil
	}
	return s.purgeWorkspaceSubjectAccessGrants(ctx, q, wsID, subjectType, subjectID)
}

// deleteWorkspaceScopeAccessGrants removes all workspace-scoped grants for a workspace.
func (s *Service) deleteWorkspaceScopeAccessGrants(ctx context.Context, q grantDB, wsID string) error {
	if !s.Cfg.DualWriteAccessGrants() {
		return nil
	}
	_, err := q.Exec(ctx, `delete from flutics.access_grants where scope_type = 'workspace' and scope_id = $1`, wsID)
	return err
}

// syncWorkspaceSubjectAccessGrants mirrors workspace role_bindings into access_grants (dual-write).
func (s *Service) syncWorkspaceSubjectAccessGrants(ctx context.Context, tx pgx.Tx, wsID, subjectType, subjectID string, roleIDs []string) error {
	if !s.Cfg.DualWriteAccessGrants() {
		return nil
	}
	var orgID string
	if err := tx.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, wsID).Scan(&orgID); err != nil {
		return err
	}
	if err := s.purgeWorkspaceSubjectAccessGrants(ctx, tx, wsID, subjectType, subjectID); err != nil {
		return err
	}
	grantSubjectType := subjectType
	grantSubjectID := subjectID
	if subjectType == "group" {
		if ogID, ok, err := s.orgGroupIDForWorkspaceGroup(ctx, tx, orgID, subjectID); err != nil {
			return err
		} else if ok {
			grantSubjectType = "org_group"
			grantSubjectID = ogID
		}
	}
	for _, roleID := range roleIDs {
		if _, err := tx.Exec(ctx, `insert into flutics.access_grants
			(org_id, scope_type, scope_id, subject_type, subject_id, role_id)
			values ($1, 'workspace', $2, $3, $4, $5)
			on conflict do nothing`,
			orgID, wsID, grantSubjectType, grantSubjectID, roleID); err != nil {
			return err
		}
	}
	return nil
}

// orgGroupIDForWorkspaceGroup resolves a workspace group to an org_group when directory identity matches.
func (s *Service) orgGroupIDForWorkspaceGroup(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, orgID, groupID string) (ogID string, ok bool, err error) {
	err = q.QueryRow(ctx, `
		select og.id::text
		from flutics.groups g
		join flutics.org_groups og
		  on og.org_id = g.org_id
		 and og.source = g.source
		 and coalesce(og.external_id, '') = coalesce(nullif(trim(g.external_id), ''), '')
		 and og.slug = case
		       when nullif(trim(g.external_id), '') is not null then
		         lower(regexp_replace(regexp_replace(trim(g.external_id), '[^a-zA-Z0-9]+', '-', 'g'), '(^-+|-+$)', '', 'g'))
		       else g.slug
		     end
		where g.id = $1 and g.org_id = $2
		limit 1`, groupID, orgID).Scan(&ogID)
	if err == pgx.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return ogID, true, nil
}
