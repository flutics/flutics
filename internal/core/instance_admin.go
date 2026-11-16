package core

import (
	"context"
	"strings"
)

const settingInstanceAdminBackfill = "instance_admin_backfill_v1"

// EnsureInstanceAdmins backfills oldest-workspace Owners once and applies MEADOW_INSTANCE_ADMINS on every boot.
func (s *Service) EnsureInstanceAdmins(ctx context.Context) error {
	if err := s.backfillInstanceAdminsIfNeeded(ctx); err != nil {
		return err
	}
	for _, email := range s.Cfg.InstanceAdminEmails {
		email = strings.TrimSpace(strings.ToLower(email))
		if email == "" {
			continue
		}
		_, err := s.DB.Exec(ctx, `update meadow.users set is_instance_admin = true where lower(email) = $1`, email)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) backfillInstanceAdminsIfNeeded(ctx context.Context) error {
	var adminCount int
	if err := s.DB.QueryRow(ctx, `select count(*) from meadow.users where is_instance_admin`).Scan(&adminCount); err != nil {
		return err
	}
	if adminCount > 0 {
		return s.markInstanceAdminBackfillDone(ctx)
	}
	var done bool
	_ = s.DB.QueryRow(ctx, `select exists(select 1 from meadow.instance_settings where key = $1)`, settingInstanceAdminBackfill).Scan(&done)
	if done {
		return nil
	}
	var wsID string
	err := s.DB.QueryRow(ctx, `select id::text from meadow.workspaces order by created_at asc limit 1`).Scan(&wsID)
	if err != nil && !noRows(err) {
		return err
	}
	if wsID != "" {
		ownerRole := s.BuiltinRoleID(ctx, "Owner")
		if ownerRole != "" {
			tag, err := s.DB.Exec(ctx, `update meadow.users u set is_instance_admin = true
				where exists(
					select 1 from meadow.role_bindings rb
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
	_, err := s.DB.Exec(ctx, `insert into meadow.instance_settings(key, config, updated_at) values ($1,'{}'::jsonb,now())
		on conflict (key) do nothing`, settingInstanceAdminBackfill)
	return err
}

// IsInstanceAdmin reports the explicit instance admin flag.
func (s *Service) IsInstanceAdmin(ctx context.Context, userID string) bool {
	if userID == "" {
		return false
	}
	var ok bool
	if err := s.DB.QueryRow(ctx, `select is_instance_admin from meadow.users where id = $1`, userID).Scan(&ok); err != nil {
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
	rows, err := s.DB.Query(ctx, `select id::text, email, name from meadow.users where is_instance_admin order by lower(email)`)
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
	tag, err := s.DB.Exec(ctx, `update meadow.users set is_instance_admin = true where id = $1`, userID)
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
	rows, err := tx.Query(ctx, `select id::text from meadow.users where is_instance_admin for update`)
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
	if err := tx.QueryRow(ctx, `select is_instance_admin from meadow.users where id = $1`, userID).Scan(&targetAdmin); err != nil {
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
	if _, err := tx.Exec(ctx, `update meadow.users set is_instance_admin = false where id = $1`, userID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Audit(ctx, "", actorID, "user", "instance_admin.revoke", userID, nil)
	return nil
}

// GuardSCIMDeactivation keeps at least one active instance administrator able
// to manage the deployment when a directory suspends or deprovisions a user.
func (s *Service) GuardSCIMDeactivation(ctx context.Context, userID string) error {
	var admin, anotherActive bool
	err := s.DB.QueryRow(ctx, `select u.is_instance_admin, exists(
		select 1 from meadow.users other
		where other.is_instance_admin and other.status = 'active' and other.id <> u.id)
		from meadow.users u where u.id = $1`, userID).Scan(&admin, &anotherActive)
	if noRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if admin && !anotherActive {
		return errf(409, "cannot suspend or deprovision the last active instance admin")
	}
	return nil
}
