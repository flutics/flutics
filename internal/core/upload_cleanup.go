package core

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/db"
)

const uploadCleanupBatch = 500

// UploadCleanupJob deletes expired and abandoned staged uploads (leader-elected).
func (s *Service) UploadCleanupJob(ctx context.Context) error {
	return db.WithLock(ctx, s.DB, db.LockUploadCleanup, func(*pgxpool.Conn) error {
		var expired, abandoned, orphanChunks int64
		for {
			tag, err := s.DB.Exec(ctx, `
				with doomed as (
					select id from meadow.app_uploads
					where expires_at < now()
					   or (consumed_at is null and created_at < now() - interval '24 hours')
					limit $1
				)
				delete from meadow.app_uploads u using doomed d where u.id = d.id`, uploadCleanupBatch)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				break
			}
			expired += tag.RowsAffected()
		}
		tag, err := s.DB.Exec(ctx, `
			delete from meadow.app_upload_chunks c
			where not exists (select 1 from meadow.app_uploads u where u.id = c.upload_id)
			and ctid in (select ctid from meadow.app_upload_chunks limit $1)`, uploadCleanupBatch)
		if err != nil {
			return err
		}
		orphanChunks = tag.RowsAffected()
		if expired+abandoned+orphanChunks > 0 {
			meta := map[string]any{"expired_or_stale": expired, "orphan_chunks": orphanChunks}
			s.Audit(ctx, "", "", "", "upload.cleanup", "", meta)
			slog.InfoContext(ctx, "upload cleanup", "removed_uploads", expired, "orphan_chunks", orphanChunks)
		}
		return nil
	})
}
