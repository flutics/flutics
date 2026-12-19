package core

import (
	"context"
	"strings"
)

// OrgRole is a built-in or custom role in the org catalog (workspace_id null).
type OrgRole struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
}

func (s *Service) bumpOrgGrantsEpoch(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, `update flutics.orgs set grants_epoch = grants_epoch + 1 where id = current_setting('flutics.org_id', true)::uuid`)
	return err
}

// ListOrgRoles lists built-ins and custom roles for the request org.
func (s *Service) ListOrgRoles(ctx context.Context) ([]*OrgRole, error) {
	rows, err := s.DB.Query(ctx, `select r.id, r.name, r.description, r.builtin,
		coalesce((select array_agg(permission order by permission) from flutics.role_permissions rp where rp.role_id = r.id), '{}')
		from flutics.roles r
		where r.workspace_id is null
		order by r.builtin desc, r.position, r.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OrgRole{}
	for rows.Next() {
		r := &OrgRole{}
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &r.Builtin, &r.Permissions); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) orgRoleByID(ctx context.Context, roleID string) (builtin bool, err error) {
	var ws *string
	err = s.DB.QueryRow(ctx, `select workspace_id, builtin from flutics.roles where id = $1`, roleID).Scan(&ws, &builtin)
	if noRows(err) || ws != nil {
		return false, ErrNotFound
	}
	return builtin, err
}

// CreateOrgRole adds a custom org-scoped role.
func (s *Service) CreateOrgRole(ctx context.Context, name, desc string, perms []string) (*OrgRole, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(400, "name is required")
	}
	if err := validPerms(perms); err != nil {
		return nil, err
	}
	oid, err := s.OrgID(ctx)
	if err != nil {
		return nil, err
	}
	var id string
	err = s.DB.QueryRow(ctx, `insert into flutics.roles(org_id, workspace_id, name, description) values ($1,null,$2,$3) returning id`,
		oid, name, desc).Scan(&id)
	if isUnique(err) {
		return nil, errf(409, "a role with this name already exists")
	}
	if err != nil {
		return nil, err
	}
	if err := s.setRolePerms(ctx, id, perms); err != nil {
		return nil, err
	}
	if err := s.bumpOrgGrantsEpoch(ctx); err != nil {
		return nil, err
	}
	return s.GetOrgRole(ctx, id)
}

// GetOrgRole returns one org role by id.
func (s *Service) GetOrgRole(ctx context.Context, id string) (*OrgRole, error) {
	rs, err := s.ListOrgRoles(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, ErrNotFound
}

// UpdateOrgRole updates a custom org role.
func (s *Service) UpdateOrgRole(ctx context.Context, roleID string, name, desc *string, perms []string) (*OrgRole, error) {
	builtin, err := s.orgRoleByID(ctx, roleID)
	if err != nil {
		return nil, err
	}
	if builtin {
		return nil, errf(400, "built-in roles cannot be changed; create a custom role instead")
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, errf(400, "name is required")
		}
		if _, err := s.DB.Exec(ctx, `update flutics.roles set name = $2 where id = $1`, roleID, strings.TrimSpace(*name)); err != nil {
			if isUnique(err) {
				return nil, errf(409, "a role with this name already exists")
			}
			return nil, err
		}
	}
	if desc != nil {
		if _, err := s.DB.Exec(ctx, `update flutics.roles set description = $2 where id = $1`, roleID, *desc); err != nil {
			return nil, err
		}
	}
	if perms != nil {
		if err := validPerms(perms); err != nil {
			return nil, err
		}
		if err := s.setRolePerms(ctx, roleID, perms); err != nil {
			return nil, err
		}
	}
	if err := s.bumpOrgGrantsEpoch(ctx); err != nil {
		return nil, err
	}
	return s.GetOrgRole(ctx, roleID)
}

// roleInUseQuery counts what a role delete would cascade away. Legacy role_bindings are
// not maintained in grants-v2 write mode, so stale rows there must not block a delete.
func (s *Service) roleInUseQuery() string {
	bindings := "(select count(*) from flutics.role_bindings where role_id = $1)"
	if s.Cfg.WriteAccessGrantsOnly() {
		bindings = "0"
	}
	return `select ` + bindings + ` +
		(select count(*) from flutics.access_grants where role_id = $1) +
		(select count(*) from flutics.idp_group_mappings where role_id = $1) +
		(select count(*) from flutics.idp_role_grants where role_id = $1)`
}

// DeleteOrgRole removes a custom org role.
func (s *Service) DeleteOrgRole(ctx context.Context, roleID string) error {
	builtin, err := s.orgRoleByID(ctx, roleID)
	if err != nil {
		return err
	}
	if builtin {
		return errf(400, "built-in roles cannot be deleted")
	}
	// Lock the role row so a concurrent assignment (FK insert takes KEY SHARE) cannot slip in
	// between the check and the delete and be cascade-deleted.
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select 1 from flutics.roles where id = $1 for update`, roleID); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx, s.roleInUseQuery(), roleID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errf(409, "role is still assigned; remove its assignments before deleting it")
	}
	if _, err := tx.Exec(ctx, `delete from flutics.roles where id = $1`, roleID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.bumpOrgGrantsEpoch(ctx)
}
