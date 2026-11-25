package core

import (
	"context"
	"strings"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

const defaultWorkspaceName = "Default"
const defaultWorkspaceSlug = "default"

// cellOrgMemberRole maps cloud org_members.role to the cell org_members.role column.
func cellOrgMemberRole(cloudRole string) string {
	switch strings.ToLower(strings.TrimSpace(cloudRole)) {
	case "owner", "admin":
		return "admin"
	default:
		return "member"
	}
}

func cloudOrgOwner(cloudRole string) bool {
	return strings.EqualFold(strings.TrimSpace(cloudRole), "owner")
}

// EnsureBuiltinsAllOrgs seeds built-in roles per tenant org (cell mode).
func (s *Service) EnsureBuiltinsAllOrgs(ctx context.Context) error {
	if !s.Cfg.Cell.Mode {
		return rbac.EnsureBuiltins(ctx, s.DB)
	}
	sys := org.WithSystem(ctx)
	rows, err := s.DB.Query(sys, `select id from flutics.orgs where status = 'active' order by slug`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id org.ID
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if err := rbac.EnsureBuiltins(org.WithContext(ctx, id), s.DB); err != nil {
			return err
		}
	}
	return rows.Err()
}

// EnsureDefaultWorkspace ensures every org has a workspace named Default (slug default).
// When ownerUserID is set, that user becomes workspace Owner; idempotent.
func (s *Service) EnsureDefaultWorkspace(ctx context.Context, oid org.ID, ownerUserID string) error {
	ctx = org.WithContext(ctx, oid)
	var wsID string
	err := s.DB.QueryRow(ctx, `select id::text from flutics.workspaces where org_id = $1 and slug = $2`,
		oid.String(), defaultWorkspaceSlug).Scan(&wsID)
	if noRows(err) {
		_, err = s.CreateWorkspace(ctx, oid.String(), defaultWorkspaceName, defaultWorkspaceSlug, ownerUserID)
		return err
	}
	if err != nil {
		return err
	}
	if strings.TrimSpace(ownerUserID) == "" {
		return nil
	}
	if !s.IsMember(ctx, wsID, ownerUserID) {
		if err := s.AddMember(ctx, wsID, ownerUserID, "local"); err != nil {
			return err
		}
	}
	if roleID := s.BuiltinRoleID(ctx, "Owner"); roleID != "" {
		return s.BindRole(ctx, wsID, roleID, "user", ownerUserID)
	}
	return nil
}

// AttachDefaultWorkspaceAdmins adds org admins and instance admins to the Default workspace.
func (s *Service) AttachDefaultWorkspaceAdmins(ctx context.Context, oid org.ID) error {
	tenant := org.WithContext(ctx, oid)
	rows, err := s.DB.Query(tenant, `select distinct u.id::text
		from flutics.users u
		join flutics.org_members m on m.user_id = u.id and m.org_id = $1
		where u.org_id = $1 and (m.role = 'admin' or u.is_instance_admin = true)`, oid.String())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return err
		}
		if err := s.EnsureDefaultWorkspace(tenant, oid, uid); err != nil {
			return err
		}
	}
	return rows.Err()
}

// EnsureDefaultWorkspaces creates missing Default workspaces for every active org.
func (s *Service) EnsureDefaultWorkspaces(ctx context.Context) error {
	if !s.Cfg.Cell.Mode {
		return nil
	}
	sys := org.WithSystem(ctx)
	rows, err := s.DB.Query(sys, `select id from flutics.orgs where status = 'active' order by slug`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id org.ID
		if err := rows.Scan(&id); err != nil {
			return err
		}
		octx := org.WithContext(ctx, id)
		if err := s.EnsureDefaultWorkspace(octx, id, ""); err != nil {
			return err
		}
		if err := s.AttachDefaultWorkspaceAdmins(octx, id); err != nil {
			return err
		}
	}
	return rows.Err()
}
