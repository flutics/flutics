package testdb

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AssertNonSuperuser fails when the pool role can bypass FORCE RLS.
func AssertNonSuperuser(t *testing.T, pool *pgxpool.Pool, ctx context.Context) {
	t.Helper()
	var super, bypass bool
	if err := pool.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = current_user`).Scan(&super, &bypass); err != nil {
		t.Fatalf("role check: %v", err)
	}
	if super || bypass {
		t.Fatalf("tests must run as a non-superuser role (super=%v bypass=%v)", super, bypass)
	}
}
