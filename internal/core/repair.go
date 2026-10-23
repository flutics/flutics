package core

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/meadow-platform/meadow/internal/manifest"
)

// RepairDatabase recreates missing per-app Postgres roles, RLS policies, grants,
// and cross-app import privileges from each app's live manifest. Safe to run
// repeatedly (for example after a logical restore).
func (s *Service) RepairDatabase(ctx context.Context, log *slog.Logger) (int, error) {
	rows, err := s.DB.Query(ctx, `select a.id, a.workspace_id, a.schema_name, v.manifest
		from meadow.apps a
		join meadow.app_versions v on v.id = a.current_version_id
		where a.current_version_id is not null
		order by a.slug`)
	if err != nil {
		return 0, err
	}
	type app struct {
		id, wsID, schema string
		manifest         []byte
	}
	apps := []app{}
	for rows.Next() {
		var a app
		if err := rows.Scan(&a.id, &a.wsID, &a.schema, &a.manifest); err != nil {
			rows.Close()
			return 0, err
		}
		apps = append(apps, a)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()

	for _, a := range apps {
		m, err := manifest.FromJSON(a.manifest)
		if err != nil {
			return 0, fmt.Errorf("app %s manifest: %w", a.id, err)
		}
		n := names(a.id, a.wsID, a.schema)
		steps := manifest.RepairSteps(m, n)
		if len(steps) == 0 {
			continue
		}
		tx, err := s.DB.Begin(ctx)
		if err != nil {
			return 0, err
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, fmt.Sprintf(`set local search_path = %s, meadow_rt, pg_catalog`, manifest.QuoteIdent(a.schema))); err != nil {
			return 0, err
		}
		for _, st := range steps {
			if err := execPlanStep(ctx, tx, st, n, m.Tables); err != nil {
				return 0, fmt.Errorf("repair %s (%s %s): %w", m.Slug, st.Op, st.Target, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		if log != nil {
			log.Info("repaired app database privileges", "app", m.Slug, "schema", a.schema, "steps", len(steps))
		}
	}

	for _, a := range apps {
		if err := syncImporterPrivileges(ctx, s.DB, a.id); err != nil {
			return 0, fmt.Errorf("repair import grants for %s: %w", a.id, err)
		}
	}
	return len(apps), nil
}
