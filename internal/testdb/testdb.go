// Package testdb provisions an isolated, freshly migrated database per test package.
package testdb

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/rbac"
	"github.com/meadow-platform/meadow/internal/storage"
)

// Open returns a pool on a clean, migrated database named meadow_test_<name>,
// a test config and local storage. Tests are skipped when Postgres is unreachable.
func Open(t *testing.T, name string) (*pgxpool.Pool, config.Config, storage.Storage) {
	t.Helper()
	ctx := context.Background()
	admin := os.Getenv("MEADOW_TEST_DATABASE_URL")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available (%v); set MEADOW_TEST_DATABASE_URL", err)
	}
	dbname := "meadow_test_" + name
	var exists bool
	conn.QueryRow(ctx, `select exists(select 1 from pg_database where datname = $1)`, dbname).Scan(&exists)
	if !exists {
		if _, err := conn.Exec(ctx, "create database "+dbname); err != nil {
			t.Fatalf("create test db: %v", err)
		}
	}
	conn.Close(ctx)
	url := replaceDB(admin, dbname)
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	rows, _ := pool.Query(ctx, `select nspname from pg_namespace where nspname like 'app\_%' or nspname like 'exports\_app\_%' or nspname in ('meadow','meadow_rt')`)
	schemas := []string{}
	for rows.Next() {
		var s string
		rows.Scan(&s)
		schemas = append(schemas, s)
	}
	rows.Close()
	for _, s := range schemas {
		if _, err := pool.Exec(ctx, fmt.Sprintf(`drop schema if exists "%s" cascade`, s)); err != nil {
			t.Fatal(err)
		}
	}
	pool.Exec(ctx, `drop table if exists public.meadow_schema_migrations`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := rbac.EnsureBuiltins(ctx, pool); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.WebhookAllow = []string{"127.0.0.1"}
	st, _ := storage.New("local", cfg.DataDir, "")
	return pool, cfg, st
}

func replaceDB(url, name string) string {
	q := ""
	if i := strings.Index(url, "?"); i >= 0 {
		url, q = url[:i], url[i:]
	}
	i := strings.LastIndex(url, "/")
	return url[:i+1] + name + q
}
