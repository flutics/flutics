package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/manifest"
)

// Retention bounds for a workspace's archived rows. Mirrors the migration check.
const (
	minDeletedRetentionDays = 1
	maxDeletedRetentionDays = 3650
)

// SetWorkspaceDeletedRetention stores how long a deleted row is kept before the
// purge hard-deletes it.
func (s *Service) SetWorkspaceDeletedRetention(ctx context.Context, wsID string, days int) error {
	if days < minDeletedRetentionDays || days > maxDeletedRetentionDays {
		return errf(400, "deleted_retention_days must be between %d and %d", minDeletedRetentionDays, maxDeletedRetentionDays)
	}
	tag, err := s.DB.Exec(ctx, `update meadow.workspaces set deleted_retention_days = $2 where id = $1`, wsID, days)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// WorkspaceDeletedRetention reads the retention window in days (30 by default).
func (s *Service) WorkspaceDeletedRetention(ctx context.Context, wsID string) (int, error) {
	var days int
	err := s.DB.QueryRow(ctx, `select deleted_retention_days from meadow.workspaces where id = $1`, wsID).Scan(&days)
	return days, err
}

// PurgeDeletedRows hard-deletes rows whose archive window has passed, in every
// app schema, as the system connection. Cascade then fires normally: dependent
// rows go with the archived row, which is why the trigger lets an already
// archived row through. Runs under the retention cluster lock.
func (s *Service) PurgeDeletedRows(ctx context.Context) error {
	return db.WithLock(ctx, s.DB, db.LockDeletedPurge, func(*pgxpool.Conn) error {
		rows, err := s.DB.Query(ctx, `select a.schema_name, w.deleted_retention_days from meadow.apps a
			join meadow.workspaces w on w.id = a.workspace_id`)
		if err != nil {
			return err
		}
		type target struct {
			schema string
			days   int
		}
		targets := []target{}
		for rows.Next() {
			var t target
			if err := rows.Scan(&t.schema, &t.days); err != nil {
				rows.Close()
				return err
			}
			targets = append(targets, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, t := range targets {
			rel, err := s.purgeSchema(ctx, t.schema, t.days)
			if err != nil {
				return fmt.Errorf("%s: %w", t.schema, err)
			}
			if rel > 0 {
				slog.InfoContext(ctx, "deleted rows purged", "schema", t.schema, "deleted", rel, "retention_days", t.days)
			}
		}
		return nil
	})
}

// purgeSchema purges one app schema in a single transaction.
func (s *Service) purgeSchema(ctx context.Context, schema string, days int) (int64, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var rel int64
	for _, t := range s.appTables(ctx, schema) {
		T := manifest.QuoteIdent(schema) + "." + manifest.QuoteIdent(t)
		tag, err := tx.Exec(ctx, fmt.Sprintf(`delete from %s where deleted_at < now() - make_interval(days => $1)`, T), days)
		if err != nil {
			// A publish can drop a table between the listing and the delete.
			continue
		}
		rel += tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return rel, nil
}

// appTables lists the base tables of an app schema that carry the archive columns.
func (s *Service) appTables(ctx context.Context, schema string) []string {
	rows, err := s.DB.Query(ctx, `select c.relname from pg_class c join pg_namespace n on n.oid = c.relnamespace
		where n.nspname = $1 and c.relkind = 'r'
		and exists (select 1 from pg_attribute a where a.attrelid = c.oid and a.attname = 'deleted_at' and not a.attisdropped)`, schema)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out = append(out, name)
		}
	}
	return out
}
