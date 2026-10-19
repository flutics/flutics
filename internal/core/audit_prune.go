package core

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/db"
)

// PruneAuditJob runs under a cluster advisory lock (one instance per day).
func (s *Service) PruneAuditJob(ctx context.Context) error {
	return db.WithLock(ctx, s.DB, db.LockAuditPrune, func(*pgxpool.Conn) error {
		n, err := s.PruneAuditEvents(ctx, s.Cfg.AuditRetentionDays)
		if err != nil {
			return err
		}
		if n > 0 {
			slog.InfoContext(ctx, "audit retention prune", "deleted", n, "retention_days", s.Cfg.AuditRetentionDays)
		}
		return nil
	})
}
