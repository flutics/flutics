package db

import (
	"context"

	"github.com/flutics/flutics/internal/org"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RanAppSQL marks a connection, in PgConn.CustomData, that ran app SQL.
const RanAppSQL = "flutics_ran_app_sql"

// PooledSessionReset gives a connection that ran app SQL a clean session before
// the pool hands it out again: settings, temporary tables, prepared statements,
// cursors, advisory locks and LISTENs. One that cannot be reset is closed.
func PooledSessionReset(cfg *pgxpool.Config) {
	prev := cfg.AfterRelease
	cfg.AfterRelease = func(conn *pgx.Conn) bool {
		if v, _ := conn.PgConn().CustomData()[RanAppSQL].(bool); v {
			if _, err := conn.Exec(context.Background(), "discard all"); err != nil {
				return false
			}
			// DISCARD ALL dropped the statements; pgx must forget them too.
			if err := conn.DeallocateAll(context.Background()); err != nil {
				return false
			}
			delete(conn.PgConn().CustomData(), RanAppSQL)
		}
		if prev != nil {
			return prev(conn)
		}
		return true
	}
}

// OrgIsolation enables per-connection flutics.org_id for FORCE RLS (see migration 0045).
func OrgIsolation(cfg *pgxpool.Config, cellMode bool) {
	prev := cfg.AfterRelease
	cfg.BeforeAcquire = func(ctx context.Context, conn *pgx.Conn) bool {
		id, hasOrg := org.FromContext(ctx)
		if cellMode {
			if hasOrg && id != (org.ID{}) {
				_, err := conn.Exec(ctx, `select set_config('flutics.org_id', $1, false)`, id.String())
				return err == nil
			}
			if org.System(ctx) {
				_, _ = conn.Exec(ctx, `reset flutics.org_id`)
				return true
			}
			// ponytail: acquire without org GUC so health checks work; RLS blocks tenant data.
			_, _ = conn.Exec(ctx, `reset flutics.org_id`)
			return true
		}
		if !hasOrg || id == (org.ID{}) {
			id = org.DefaultID
		}
		_, err := conn.Exec(ctx, `select set_config('flutics.org_id', $1, false)`, id.String())
		return err == nil
	}
	cfg.AfterRelease = func(conn *pgx.Conn) bool {
		if prev != nil && !prev(conn) {
			return false
		}
		_, _ = conn.Exec(context.Background(), `reset flutics.org_id`)
		return true
	}
}
