package core

import (
	"context"
	"strings"

	"github.com/meadow-platform/meadow/internal/org"
)

// UpsertCellUser ensures a user and org membership exist for cloud handoff.
func (s *Service) UpsertCellUser(ctx context.Context, email, accountID string, oid org.ID) (string, error) {
	email = strings.TrimSpace(strings.ToLower(email))
	var uid string
	err := s.DB.QueryRow(ctx, `select id::text from meadow.users where lower(email) = $1 and org_id = $2`, email, oid.String()).Scan(&uid)
	if err == nil {
		_, _ = s.DB.Exec(ctx, `insert into meadow.org_members(org_id, user_id, role) values ($1,$2,'member') on conflict do nothing`, oid.String(), uid)
		return uid, nil
	}
	if !noRows(err) {
		return "", err
	}
	err = s.DB.QueryRow(ctx, `insert into meadow.users (org_id, email, name, status, source, external_id)
		values ($1,$2,$3,'active','sso',$4) returning id::text`,
		oid.String(), email, email, accountID).Scan(&uid)
	if err != nil {
		return "", err
	}
	_, _ = s.DB.Exec(ctx, `insert into meadow.org_members(org_id, user_id, role) values ($1,$2,'member') on conflict do nothing`, oid.String(), uid)
	return uid, nil
}
