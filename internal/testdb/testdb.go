// Package testdb provisions an isolated, freshly migrated database per test package.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	processHexOnce sync.Once
	processHex     string
)

func processHex8() string {
	processHexOnce.Do(func() {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		processHex = hex.EncodeToString(b)
	})
	return processHex
}

func testDBName(t *testing.T, prefix string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(2)
	if !ok {
		file = t.Name()
	}
	pkg := filepath.Base(filepath.Dir(file))
	pkg = strings.ReplaceAll(pkg, "/", "_")
	base := fmt.Sprintf("%s_test_%s_%s_%s", prefix, pkg, processHex8(), fnv32a(t.Name()))
	base = strings.ReplaceAll(base, "/", "_")
	if len(base) > 63 {
		base = base[:63]
	}
	return pgx.Identifier{base}.Sanitize()
}

func fnv32a(s string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("%08x", h.Sum32())
}

// Open returns a pool on a clean, migrated database, a test config and local storage.
// Tests are skipped when Postgres is unreachable.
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
	dbname := testDBName(t, name)
	if tmpl != "" {
		if _, err := conn.Exec(ctx, `create database `+dbname+` template `+pgx.Identifier{tmpl}.Sanitize()); err != nil {
			conn.Close(ctx)
			t.Fatalf("create test db: %v", err)
		}
		t.Cleanup(func() {
			c2, err := pgx.Connect(context.Background(), pgAdmin)
			if err != nil {
				return
			}
			// Our own pool's backends exit asynchronously after Close, so a drop can
			// hit "is being accessed by other users" for a few seconds. Retry, then
			// end the sessions on this test's own database (never another, and never
			// a FORCE drop), so one slow backend cannot fail a test that passed.
			var err2 error
			for i := 0; i < 50; i++ {
				if _, err2 = c2.Exec(context.Background(), `drop database if exists `+dbname); err2 == nil {
					break
				}
				_, _ = c2.Exec(context.Background(), `select pg_terminate_backend(pid) from pg_stat_activity where datname = $1 and pid <> pg_backend_pid()`, strings.Trim(dbname, `"`))
				time.Sleep(100 * time.Millisecond)
			}
			if err2 != nil {
				t.Errorf("drop %s: %v", dbname, err2)
			}
			c2.Close(context.Background())
		})
	} else {
		conn.Close(ctx)
		t.Skip(NoDatabaseMsg)
	}
	conn.Close(ctx)
	runURL := TestDatabaseURL()
	if runURL == "" {
		t.Skip(NoDatabaseMsg)
	}
	runURL = replaceDB(runURL, strings.Trim(dbname, `"`))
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
