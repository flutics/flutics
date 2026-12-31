package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

func roleBypassesRLS(ctx context.Context, pool *pgxpool.Pool) (super, bypass bool, err error) {
	err = pool.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = current_user`).Scan(&super, &bypass)
	return super, bypass, err
}

// CheckCellDatabaseRole refuses cell mode when the DB role can bypass RLS.
func CheckCellDatabaseRole(ctx context.Context, pool *pgxpool.Pool, cellMode bool) error {
	if !cellMode {
		return nil
	}
	super, bypass, err := roleBypassesRLS(ctx, pool)
	if err != nil {
		return fmt.Errorf("cell database role check: %w", err)
	}
	if super || bypass {
		return errors.New("FLUTICS_CELL_MODE requires a Postgres role without rolsuper or rolbypassrls")
	}
	return nil
}

// WarnDatabaseRole logs once when the server runs outside cell mode on a role that bypasses RLS.
func WarnDatabaseRole(ctx context.Context, pool *pgxpool.Pool, cellMode bool, log *slog.Logger) {
	if cellMode || log == nil {
		return
	}
	super, bypass, err := roleBypassesRLS(ctx, pool)
	if err != nil {
		log.Warn("database role check failed", "err", err)
		return
	}
	if super || bypass {
		log.Warn("database role bypasses row-level security; use a LOGIN CREATEROLE role for production (README Native)")
	}
}
