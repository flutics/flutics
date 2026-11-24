package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestCellModeAppRoleBoot(t *testing.T) {
	admin, _, _ := testdb.Open(t, "cell_boot")
	dbname := admin.Config().ConnConfig.Database
	admin.Close()
	appURL := testdb.AppURLForDatabase(dbname)
	if appURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	ctx := org.WithSystem(context.Background())
	pool, err := db.OpenWith(ctx, appURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.CheckCellDatabaseRole(ctx, pool, true); err != nil {
		t.Fatal(err)
	}
	if err := db.ApplyMigrations(ctx, pool, ""); err != nil {
		t.Fatal(err)
	}
	pending, err := db.Pending(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending migrations: %v", pending)
	}
	qctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := pool.Acquire(qctx)
	if err == nil {
		conn.Release()
		t.Fatal("expected acquire failure without org")
	}
}
