package testpg

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestCreateSweepsStaleAndDropsOwn(t *testing.T) {
	admin := os.Getenv("FLUTICS_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("flutics-testdb: no database")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, `create database fxt_1_deadbeef_stale`); err != nil {
		t.Fatal(err)
	}
	var own string
	t.Run("create", func(t *testing.T) {
		own = Create(t, admin, "x")
		var n int
		c.QueryRow(ctx, `select count(*) from pg_database where datname = 'fxt_1_deadbeef_stale'`).Scan(&n)
		if n != 0 {
			t.Fatal("stale database not swept")
		}
	})
	var n int
	c.QueryRow(ctx, `select count(*) from pg_database where datname like 'fxt\_%'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d databases left after test (%s)", n, own)
	}
}
