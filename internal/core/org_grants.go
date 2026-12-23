package core

import (
	"context"
	"strings"
)

// ReplaceOrgSubjectGrants replaces role grants for one subject at org/workspace/folder scope.
func (s *Service) ReplaceOrgSubjectGrants(ctx context.Context, scopeType string, scopeID *string, subjectType, subjectID string, roleIDs []string) error {
	scopeType = strings.TrimSpace(scopeType)
	subjectType = strings.TrimSpace(subjectType)
	switch scopeType {
	case "org", "workspace", "folder":
	default:
		return errf(400, "invalid scope_type %q", scopeType)
	}
	switch subjectType {
	case "user", "org_group", "group":
	default:
		return errf(400, "invalid subject_type %q", subjectType)
	}
	if scopeType == "workspace" && subjectType == "org_group" {
		return errf(400, "org_group subjects cannot use workspace scope; use org scope or workspace group roles")
	}
	if scopeType != "org" && (scopeID == nil || strings.TrimSpace(*scopeID) == "") {
		return errf(400, "scope_id is required for %s scope", scopeType)
	}
	if scopeType == "org" {
		scopeID = nil
	}
	var wsForRole string
	if scopeType == "workspace" && scopeID != nil {
		wsForRole = *scopeID
	} else if scopeType == "folder" && scopeID != nil {
		if err := s.DB.QueryRow(ctx, `select workspace_id::text from flutics.folders where id = $1`, *scopeID).Scan(&wsForRole); err != nil {
			return ErrNotFound
		}
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return err
	}
	if scopeType == "workspace" && scopeID != nil {
		var scopeOrg string
		if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, *scopeID).Scan(&scopeOrg); err != nil {
			return ErrNotFound
		}
		if scopeOrg != oid.String() {
			return ErrNotFound
		}
	}
	if scopeType == "folder" && scopeID != nil {
		var scopeOrg string
		if err := s.DB.QueryRow(ctx, `select w.org_id::text from flutics.folders f join flutics.workspaces w on w.id = f.workspace_id where f.id = $1`, *scopeID).Scan(&scopeOrg); err != nil {
			return ErrNotFound
		}
		if scopeOrg != oid.String() {
			return ErrNotFound
		}
	}
	for _, r := range roleIDs {
		if wsForRole != "" {
			if _, err := s.roleInWorkspace(ctx, wsForRole, r); err != nil {
				return errf(400, "unknown role %s", r)
			}
		} else if scopeType == "org" {
			var ok bool
			if err := s.DB.QueryRow(ctx, `select exists(select 1 from flutics.roles where id = $1 and org_id = $2 and workspace_id is null)`, r, oid).Scan(&ok); err != nil || !ok {
				return errf(400, "unknown role %s", r)
			}
		}
	}
	workspaceMirror := scopeType == "workspace" && scopeID != nil && (subjectType == "user" || subjectType == "group")
	useGrantSync := workspaceMirror && (s.Cfg.DualWriteAccessGrants() || s.Cfg.WriteAccessGrantsOnly())

	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	ownersBefore := 0
	if scopeType == "workspace" && scopeID != nil {
		if ownersBefore, err = s.lockWorkspaceAndCountOwners(ctx, tx, *scopeID); err != nil {
			return err
		}
	}

	if !useGrantSync {
		if workspaceMirror {
			if err := s.purgeWorkspaceSubjectAccessGrants(ctx, tx, *scopeID, subjectType, subjectID); err != nil {
				return err
			}
		} else {
			del := `delete from flutics.access_grants where org_id = $1 and scope_type = $2 and subject_type = $3 and subject_id = $4`
			args := []any{oid, scopeType, subjectType, subjectID}
			if scopeID == nil {
				del += ` and scope_id is null`
			} else {
				del += ` and scope_id = $5`
				args = append(args, *scopeID)
			}
			if _, err := tx.Exec(ctx, del, args...); err != nil {
				return err
			}
		}
		for _, roleID := range roleIDs {
			var sid any
			if scopeID != nil {
				sid = *scopeID
			}
			if _, err := tx.Exec(ctx, `insert into flutics.access_grants (org_id, scope_type, scope_id, subject_type, subject_id, role_id)
				values ($1,$2,$3,$4,$5,$6) on conflict do nothing`, oid, scopeType, sid, subjectType, subjectID, roleID); err != nil {
				return err
			}
		}
	}
	if workspaceMirror && !s.Cfg.WriteAccessGrantsOnly() {
		if _, err := tx.Exec(ctx, `delete from flutics.role_bindings where workspace_id = $1 and subject_type = $2 and subject_id = $3`,
			*scopeID, subjectType, subjectID); err != nil {
			return err
		}
		for _, roleID := range roleIDs {
			if _, err := tx.Exec(ctx, `insert into flutics.role_bindings(workspace_id, role_id, subject_type, subject_id, org_id)
				values ($1,$2,$3,$4,$5) on conflict do nothing`, *scopeID, roleID, subjectType, subjectID, oid); err != nil {
				return err
			}
		}
	}
	if useGrantSync {
		if err := s.syncWorkspaceSubjectAccessGrants(ctx, tx, *scopeID, subjectType, subjectID, roleIDs); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `update flutics.orgs set grants_epoch = grants_epoch + 1 where id = $1`, oid); err != nil {
		return err
	}
	if scopeType == "workspace" && scopeID != nil {
		if _, err := tx.Exec(ctx, `update flutics.workspaces set grants_epoch = grants_epoch + 1 where id = $1`, *scopeID); err != nil {
			return err
		}
		if err := s.guardWorkspaceOwners(ctx, tx, *scopeID, ownersBefore); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
