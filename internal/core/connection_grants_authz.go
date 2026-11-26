package core

import (
	"context"

	"github.com/flutics/flutics/internal/rbac"
)

func (s *Service) requireConnectionUse(ctx context.Context, userID, wsID, connID string) error {
	if !s.Cfg.ReadAccessGrants() {
		return nil
	}
	var n int
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.connection_grants where connection_id = $1`, connID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	perms, err := rbac.EffectiveForConnection(ctx, s.DB, userID, wsID, connID)
	if err != nil {
		return err
	}
	if perms.Has(rbac.ConnectionsUse) || perms.Has(rbac.ConnectionsManage) {
		return nil
	}
	return errf(403, "connection use not granted")
}

// FilterConnectionsByView drops connections the caller cannot view when grants v2 read/write and connection_grants exist.
func (s *Service) FilterConnectionsByView(ctx context.Context, userID, wsID string, cs []*ConnectionInfo) []*ConnectionInfo {
	if !s.Cfg.ReadAccessGrants() {
		return cs
	}
	var n int
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.connection_grants`).Scan(&n); err != nil || n == 0 {
		return cs
	}
	out := make([]*ConnectionInfo, 0, len(cs))
	for _, c := range cs {
		perms, err := rbac.EffectiveForConnection(ctx, s.DB, userID, wsID, c.ID)
		if err != nil {
			continue
		}
		if perms.Has(rbac.ConnectionsView) || perms.Has(rbac.ConnectionsManage) || perms.Has(rbac.ConnectionsUse) {
			out = append(out, c)
		}
	}
	return out
}
