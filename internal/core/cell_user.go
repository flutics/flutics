package core

import (
	"context"
	"strings"

	"github.com/flutics/flutics/internal/org"
)

// UpsertCellUser ensures a user and org membership exist for cloud handoff.
// cloudRole is the control-plane org_members role (e.g. owner); owners become org
// admins and instance administrators on the cell.
func (s *Service) UpsertCellUser(ctx context.Context, email, accountID, cloudRole string, oid org.ID) (string, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	memberRole := cellOrgMemberRole(cloudRole)
	var uid string
	err := s.DB.QueryRow(ctx, `select id::text from flutics.users where lower(email) = $1 and org_id = $2`, email, oid.String()).Scan(&uid)
	if err == nil {
		if !s.orgMemberExists(ctx, oid.String(), uid) {
			if err := s.enforceOrgUsersQuota(ctx, oid.String()); err != nil {
				return "", err
			}
		}
		_, _ = s.DB.Exec(ctx, `insert into flutics.org_members(org_id, user_id, role) values ($1,$2,$3)
			on conflict (org_id, user_id) do update set role = case
				when excluded.role = 'admin' then 'admin' else org_members.role end`,
			oid.String(), uid, memberRole)
		if cloudOrgOwner(cloudRole) {
			_, _ = s.DB.Exec(ctx, `update flutics.users set is_instance_admin = true where id = $1`, uid)
		}
		return uid, nil
	}
	if !noRows(err) {
		return "", err
	}
	if err := s.enforceOrgUsersQuota(ctx, oid.String()); err != nil {
		return "", err
	}
	err = s.DB.QueryRow(ctx, `insert into flutics.users (org_id, email, name, status, source, external_id)
		values ($1,$2,$3,'active','sso',$4) returning id::text`,
		oid.String(), email, email, accountID).Scan(&uid)
	if err != nil {
		return "", err
	}
	_, _ = s.DB.Exec(ctx, `insert into flutics.org_members(org_id, user_id, role) values ($1,$2,$3)
		on conflict (org_id, user_id) do update set role = excluded.role`,
		oid.String(), uid, memberRole)
	if cloudOrgOwner(cloudRole) {
		_, _ = s.DB.Exec(ctx, `update flutics.users set is_instance_admin = true where id = $1`, uid)
	}
	return uid, nil
}

// EnsureOrgMember inserts a flutics.org_members row when absent (cell directory users).
func (s *Service) EnsureOrgMember(ctx context.Context, oid org.ID, userID, role string) error {
	if role == "" {
		role = "member"
	}
	if !s.orgMemberExists(ctx, oid.String(), userID) {
		if err := s.enforceOrgUsersQuota(ctx, oid.String()); err != nil {
			return err
		}
	}
	_, err := s.DB.Exec(ctx, `insert into flutics.org_members(org_id, user_id, role) values ($1,$2,$3) on conflict do nothing`,
		oid.String(), userID, role)
	return err
}
