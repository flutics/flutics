package db_test

import (
	"context"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/flutics/flutics/internal/testpg"
)

// N instances start at once against an empty database: migrations apply once
// and every instance succeeds.
func TestMigrationsRaceSafely(t *testing.T) {
	ctx := context.Background()
	admin := testdb.TestDatabaseURL()
	if admin == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	url := testpg.Create(t, admin, "migrate_race")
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
	p.QueryRow(ctx, `select count(*) from public.flutics_schema_migrations`).Scan(&applied)
	pending, _ := db.Pending(ctx, p)
	if applied == 0 || len(pending) != 0 {
		t.Fatalf("applied %d pending %v", applied, pending)
	}
}
