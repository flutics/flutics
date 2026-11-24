package db_test

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/db"
)

// N instances start at once against an empty database: migrations apply once
// and every instance succeeds.
func TestMigrationsRaceSafely(t *testing.T) {
	ctx := context.Background()
	admin := config.Env("TEST_DATABASE_URL", "")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	conn.Exec(ctx, `drop database if exists meadow_test_migrate_race with (force)`)
	if _, err := conn.Exec(ctx, `create database meadow_test_migrate_race`); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)
	i := strings.LastIndex(strings.Split(admin, "?")[0], "/")
	url := admin[:i+1] + "meadow_test_migrate_race"
	if q := strings.Index(admin, "?"); q >= 0 {
		url += admin[q:]
	}
	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := db.OpenWith(ctx, url, db.Options{MaxConns: 2})
			if err != nil {
				errs <- err
				return
			}
			defer p.Close()
			errs <- db.Migrate(ctx, p)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("instance failed: %v", err)
		}
	}
	p, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var applied int
	p.QueryRow(ctx, `select count(*) from public.meadow_schema_migrations`).Scan(&applied)
	pending, _ := db.Pending(ctx, p)
	if applied == 0 || len(pending) != 0 {
		t.Fatalf("applied %d pending %v", applied, pending)
	}
}
