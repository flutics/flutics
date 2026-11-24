package db_test

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestApplyMigrationsSkipsWhenCurrent(t *testing.T) {
	pool, _, _ := testdb.Open(t, "migrate_skip")
	if err := db.ApplyMigrations(org.WithSystem(context.Background()), pool, ""); err != nil {
		t.Fatal(err)
	}
	pending, err := db.Pending(org.WithSystem(context.Background()), pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending %v", pending)
	}
}
