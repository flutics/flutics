package core

import (
	"context"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/manifest"
)

const deletedRetentionDays = 30

// PurgeDeletedRows hard-deletes rows whose archive window has passed, in every
// app schema, as the system connection. Cascade then fires normally: dependent
// rows go with the archived row, which is why the trigger lets an already
// archived row through. Restricted-FK children are purged before their parents.
// Runs under the retention cluster lock.
func (s *Service) PurgeDeletedRows(ctx context.Context) error {
	return db.WithLock(ctx, s.DB, db.LockDeletedPurge, func(*pgxpool.Conn) error {
		rows, err := s.DB.Query(ctx, `select schema_name from meadow.apps`)
		if err != nil {
			return err
		}
		schemas := []string{}
		for rows.Next() {
			var schema string
			if err := rows.Scan(&schema); err != nil {
				rows.Close()
				return err
			}
			schemas = append(schemas, schema)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, schema := range schemas {
			rel, err := s.purgeSchema(ctx, schema)
			if err != nil {
				return fmt.Errorf("%s: %w", schema, err)
			}
			if rel > 0 {
				slog.InfoContext(ctx, "deleted rows purged", "schema", schema, "deleted", rel, "retention_days", deletedRetentionDays)
			}
		}
		return nil
	})
}

// purgeSchema purges one app schema in a single transaction.
func (s *Service) purgeSchema(ctx context.Context, schema string) (int64, error) {
	tables, err := s.appTables(ctx, schema)
	if err != nil {
		return 0, err
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var rel int64
	for _, t := range tables {
		T := manifest.QuoteIdent(schema) + "." + manifest.QuoteIdent(t)
		tag, err := tx.Exec(ctx, fmt.Sprintf(`delete from %s where deleted_at < now() - make_interval(days => $1)`, T), deletedRetentionDays)
		if err != nil {
			return 0, err
		}
		rel += tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return rel, nil
}

// appTables lists archive tables in child-before-parent FK order.
func (s *Service) appTables(ctx context.Context, schema string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `select c.relname, coalesce(p.relname, '') from pg_class c
		join pg_namespace n on n.oid = c.relnamespace
		left join pg_constraint fk on fk.conrelid = c.oid and fk.contype = 'f'
		left join pg_class p on p.oid = fk.confrelid and p.relnamespace = n.oid
		where n.nspname = $1 and c.relkind = 'r'
		and exists (select 1 from pg_attribute a where a.attrelid = c.oid and a.attname = 'deleted_at' and not a.attisdropped)`, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tables := map[string]bool{}
	parents := map[string][]string{}
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			return nil, err
		}
		tables[child] = true
		if parent != "" {
			parents[child] = append(parents[child], parent)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(tables))
	for name := range tables {
		names = append(names, name)
	}
	sort.Strings(names)
	for child := range parents {
		sort.Strings(parents[child])
	}

	// Visit referenced parents before appending each child, then reverse the
	// topological order so RESTRICT-constrained children are deleted first.
	visited := map[string]bool{}
	ordered := make([]string, 0, len(names))
	var visit func(string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		for _, parent := range parents[name] {
			if tables[parent] {
				visit(parent)
			}
		}
		ordered = append(ordered, name)
	}
	for _, name := range names {
		visit(name)
	}
	for i, j := 0, len(ordered)-1; i < j; i, j = i+1, j-1 {
		ordered[i], ordered[j] = ordered[j], ordered[i]
	}
	return ordered, nil
}
