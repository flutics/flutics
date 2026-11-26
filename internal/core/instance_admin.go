package core

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

const settingInstanceAdminBackfill = "instance_admin_backfill_v1"

// EnsureInstanceAdmins backfills oldest-workspace Owners once and applies FLUTICS_INSTANCE_ADMINS on every boot.
func (s *Service) EnsureInstanceAdmins(ctx context.Context) error {
	if err := s.backfillInstanceAdminsIfNeeded(ctx); err != nil {
		return err
	}
	for _, email := range s.Cfg.InstanceAdminEmails {
		email = strings.TrimSpace(strings.ToLower(email))
		if email == "" {
			continue
		}
		_, err := s.DB.Exec(ctx, `update flutics.users set is_instance_admin = true where lower(email) = $1`, email)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) backfillInstanceAdminsIfNeeded(ctx context.Context) error {
	var adminCount int
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.users where is_instance_admin`).Scan(&adminCount); err != nil {
		return err
	}
	if adminCount > 0 {
		return s.markInstanceAdminBackfillDone(ctx)
	}
	var done bool
	_ = s.DB.QueryRow(ctx, `select exists(select 1 from flutics.instance_settings where key = $1)`, settingInstanceAdminBackfill).Scan(&done)
	if done {
		return nil
	}
	var wsID string
	err := s.DB.QueryRow(ctx, `select id::text from flutics.workspaces order by created_at asc limit 1`).Scan(&wsID)
	if err != nil && !noRows(err) {
		return err
	}
	if wsID != "" {
		ownerRole := s.BuiltinRoleID(ctx, "Owner")
		if ownerRole != "" {
			tag, err := s.DB.Exec(ctx, `update flutics.users u set is_instance_admin = true
				where exists(
					select 1 from flutics.role_bindings rb
					where rb.workspace_id = $1::uuid and rb.subject_type = 'user' and rb.subject_id = u.id and rb.role_id = $2::uuid
				)`, wsID, ownerRole)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				return s.markInstanceAdminBackfillDone(ctx)
			}
		}
	}
	return nil
}

func (s *Service) markInstanceAdminBackfillDone(ctx context.Context) error {
	oid, err := s.orgUUID(ctx)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, updated_at, org_id) values ($1,'{}'::jsonb,now(),$2)
		on conflict (key) do nothing`, settingInstanceAdminBackfill, oid)
	return err
}

// IsInstanceAdmin reports the explicit instance admin flag.
func (s *Service) IsInstanceAdmin(ctx context.Context, userID string) bool {
	if userID == "" {
		return false
	}
	var ok bool
	if err := s.DB.QueryRow(ctx, `select is_instance_admin from flutics.users where id = $1`, userID).Scan(&ok); err != nil {
		return false
	}
	return ok
}

type InstanceAdminUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

func (s *Service) ListInstanceAdmins(ctx context.Context) ([]InstanceAdminUser, error) {
	rows, err := s.DB.Query(ctx, `select id::text, email, name from flutics.users where is_instance_admin order by lower(email)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InstanceAdminUser
	for rows.Next() {
		var u InstanceAdminUser
		if err := rows.Scan(&u.ID, &u.Email, &u.Name); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) GrantInstanceAdmin(ctx context.Context, userID, actorID string) error {
	if userID == "" {
		return errf(400, "user id required")
	}
	if !ValidUUID(userID) {
		return errf(400, "invalid user id")
	}
	tag, err := s.DB.Exec(ctx, `update flutics.users set is_instance_admin = true where id = $1`, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.Audit(ctx, "", actorID, "user", "instance_admin.grant", userID, nil)
	return nil
}

func (s *Service) RevokeInstanceAdmin(ctx context.Context, userID, actorID string) error {
	if userID == "" {
		return errf(400, "user id required")
	}
	if !ValidUUID(userID) {
		return errf(400, "invalid user id")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `select id::text from flutics.users where is_instance_admin order by id for update`)
	if err != nil {
		return err
	}
	var adminIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		adminIDs = append(adminIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var targetAdmin bool
	if err := tx.QueryRow(ctx, `select is_instance_admin from flutics.users where id = $1`, userID).Scan(&targetAdmin); err != nil {
		if noRows(err) {
			return ErrNotFound
		}
		return err
	}
	if !targetAdmin {
		return tx.Commit(ctx)
	}
	if len(adminIDs) <= 1 {
		return errf(409, "cannot remove the last instance admin")
	}
	if _, err := tx.Exec(ctx, `update flutics.users set is_instance_admin = false where id = $1`, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Audit(ctx, "", actorID, "user", "instance_admin.revoke", userID, nil)
	return nil
}

// SetDirectoryUserStatus applies an identity provider's activation or
// deactivation to one person. A deactivation that would leave the deployment
// with no active instance administrator is refused, and the check and the
// status change commit together, so concurrent deactivations cannot all pass it.
func (s *Service) SetDirectoryUserStatus(ctx context.Context, userID, status string) error {
	if status != "active" && status != "suspended" {
		return errf(400, "status must be active or suspended")
	}
	if status == "active" {
		return s.SetUserStatus(ctx, userID, status)
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := guardLastActiveAdmin(ctx, tx, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update flutics.users set status = 'suspended', directory_suspended = false where id = $1`, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return s.afterUserStatusChange(ctx, userID, status)
}

// DeprovisionDirectoryUser removes the person a directory deleted. wsID is the
// workspace a workspace token deprovisions from; empty means an instance token,
// which removes every membership. The last-admin check, the membership removal
// and the suspension share one transaction, so a refused change leaves no
// membership behind.
func (s *Service) DeprovisionDirectoryUser(ctx context.Context, userID, wsID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	suspend := wsID == ""
	if suspend {
		err = s.removeAllMembersTx(ctx, tx, userID)
	} else if err = s.removeMemberTx(ctx, tx, wsID, userID); err == nil {
		var others int
		if err = tx.QueryRow(ctx, `select count(*) from flutics.workspace_members where user_id = $1`, userID).Scan(&others); err == nil {
			suspend = others == 0
		}
	}
	if err != nil {
		return err
	}
	if suspend {
		if err := guardLastActiveAdmin(ctx, tx, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update flutics.users set status = 'suspended', directory_suspended = false where id = $1`, userID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if suspend {
		return s.afterUserStatusChange(ctx, userID, "suspended")
	}
	return nil
}

// guardLastActiveAdmin refuses a deactivation that would leave the deployment
// with no active instance administrator. Only deactivating an active instance
// admin locks the admin rows; everyone else changes no admin count, so their
// deactivation takes no admin-wide lock.
func guardLastActiveAdmin(ctx context.Context, tx pgx.Tx, userID string) error {
	var admin, active bool
	err := tx.QueryRow(ctx, `select is_instance_admin, status = 'active' from flutics.users where id = $1`, userID).Scan(&admin, &active)
	if noRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !admin || !active {
		return nil
	}
	rows, err := tx.Query(ctx, `select id::text, status = 'active' from flutics.users
		where is_instance_admin order by id for update`)
	if err != nil {
		return err
	}
	defer rows.Close()
	anotherActive := false
	for rows.Next() {
		var id string
		var active bool
		if err := rows.Scan(&id, &active); err != nil {
			return err
		}
		if id != userID && active {
			anotherActive = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !anotherActive {
		return errf(409, "cannot suspend or deprovision the last active instance admin")
	}
	return nil
}
