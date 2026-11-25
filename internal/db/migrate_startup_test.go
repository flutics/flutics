package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func dbURL(base, name string) string {
	q := ""
	if i := strings.Index(base, "?"); i >= 0 {
		q = base[i:]
		base = base[:i]
	}
	i := strings.LastIndex(base, "/")
	return base[:i+1] + name + q
}

func TestApplyMigrationsFreshDatabase(t *testing.T) {
	adminURL := testdb.TestPGURL()
	appBase := testdb.TestPGAppURL()
	if adminURL == "" || appBase == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	dbname := fmt.Sprintf("fresh_boot_%s", hex.EncodeToString(b))
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Skip(testdb.NoDatabaseMsg)
	}
	if _, err := admin.Exec(ctx, `create database `+pgx.Identifier{dbname}.Sanitize()); err != nil {
		admin.Close(ctx)
		t.Fatal(err)
	}
	adminDbURL := dbURL(adminURL, dbname)
	adb, err := pgx.Connect(ctx, adminDbURL)
	if err != nil {
		t.Fatal(err)
	}
	adb.Close(ctx)
	t.Cleanup(func() {
		c, _ := pgx.Connect(context.Background(), adminURL)
		if c != nil {
			_, _ = c.Exec(context.Background(), `drop database if exists `+pgx.Identifier{dbname}.Sanitize()+` with (force)`)
			c.Close(context.Background())
		}
	})
	admin.Close(ctx)
	// Empty try-it DBs use an app role that owns the database; test admin is equivalent.
	pool, err := db.OpenWith(org.WithSystem(ctx), adminDbURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.ApplyMigrations(org.WithSystem(ctx), pool, ""); err != nil {
		t.Fatal(err)
	}
	pending, err := db.Pending(org.WithSystem(ctx), pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after boot: %v", pending)
	}
}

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
