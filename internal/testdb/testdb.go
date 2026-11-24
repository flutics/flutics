// Package testdb provisions an isolated, freshly migrated database per test package.
package testdb

import (
	"context"
	"fmt"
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
	pgAdmin := TestPGURL()
	if pgAdmin == "" {
		t.Skip(NoDatabaseMsg)
	}
	tmpl := TestPGTemplate()
	conn, err := pgx.Connect(ctx, pgAdmin)
	if err != nil {
		t.Skip(NoDatabaseMsg)
	}
	dbname := "meadow_test_" + strings.ReplaceAll(name, "/", "_")
	if tmpl != "" {
		_, _ = conn.Exec(ctx, `select pg_terminate_backend(pid) from pg_stat_activity where datname = $1 and pid <> pg_backend_pid()`, dbname)
		if _, err := conn.Exec(ctx, `drop database if exists `+dbname+` with (force)`); err != nil {
			conn.Close(ctx)
			t.Fatalf("drop test db: %v", err)
		}
		if _, err := conn.Exec(ctx, `create database `+dbname+` template `+pgx.Identifier{tmpl}.Sanitize()); err != nil {
			conn.Close(ctx)
			t.Fatalf("create test db: %v", err)
		}
		t.Cleanup(func() {
			c2, _ := pgx.Connect(context.Background(), pgAdmin)
			if c2 != nil {
				c2.Exec(context.Background(), `drop database if exists `+dbname+` with (force)`)
				c2.Close(context.Background())
			}
		})
	} else {
		conn.Close(ctx)
		t.Fatal("TEST_PG_TEMPLATE not set")
	}
	conn.Close(ctx)
	runURL := TestDatabaseURL()
	if runURL == "" {
		t.Fatal("TEST_DATABASE_URL not set")
	}
	runURL = replaceDB(runURL, dbname)
	pool, err := db.Open(ctx, runURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	rows, _ := pool.Query(ctx, `select nspname from pg_namespace where nspname like 'app\_%' or nspname like 'exports\_app\_%'`)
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
