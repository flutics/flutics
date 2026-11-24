package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// CheckCellDatabaseRole refuses cell mode when the DB role can bypass RLS.
func CheckCellDatabaseRole(ctx context.Context, pool *pgxpool.Pool, cellMode bool) error {
	if !cellMode {
		return nil
	}
	var super, bypass bool
	err := pool.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = current_user`).Scan(&super, &bypass)
	if err != nil {
		return fmt.Errorf("cell database role check: %w", err)
	}
	if super || bypass {
		return errors.New("FLUTICS_CELL_MODE requires a Postgres role without rolsuper or rolbypassrls")
	}
	return nil
}
