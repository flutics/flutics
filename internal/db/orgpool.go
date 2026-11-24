package db

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/org"
)

// OrgIsolation enables per-connection meadow.org_id for FORCE RLS (see migration 0045).
func OrgIsolation(cfg *pgxpool.Config, cellMode bool) {
	cfg.BeforeAcquire = func(ctx context.Context, conn *pgx.Conn) bool {
		if org.SessionLookup(ctx) {
			_, err := conn.Exec(ctx, `select set_config('meadow.session_lookup', 'on', false)`)
			return err == nil
		}
		id, hasOrg := org.FromContext(ctx)
		if cellMode {
			if hasOrg && id != (org.ID{}) {
				_, err := conn.Exec(ctx, `select set_config('meadow.org_id', $1, false)`, id.String())
				return err == nil
			}
			if org.System(ctx) {
				_, _ = conn.Exec(ctx, `reset meadow.org_id`)
				_, _ = conn.Exec(ctx, `reset meadow.session_lookup`)
				return true
			}
			// ponytail: acquire without org GUC so health checks work; RLS blocks tenant data.
			_, _ = conn.Exec(ctx, `reset meadow.org_id`)
			_, _ = conn.Exec(ctx, `reset meadow.session_lookup`)
			return true
		}
		if !hasOrg || id == (org.ID{}) {
			id = org.DefaultID
		}
		_, err := conn.Exec(ctx, `select set_config('meadow.org_id', $1, false)`, id.String())
		return err == nil
	}
	cfg.AfterRelease = func(conn *pgx.Conn) bool {
		_, _ = conn.Exec(context.Background(), `reset meadow.org_id`)
		_, _ = conn.Exec(context.Background(), `reset meadow.session_lookup`)
		return true
	}
}
