package seed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/rbac"
	"github.com/meadow-platform/meadow/internal/storage"
)

const nosuRole, nosuDB = "meadow_test_seed_nosu", "meadow_test_seed_nosu"

func nonSuperuserPool(t *testing.T) *pgxpool.Pool {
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
	var canCreate bool
	conn.QueryRow(ctx, `select rolsuper or rolcreaterole from pg_roles where rolname = current_user`).Scan(&canCreate)
	if !canCreate {
		conn.Close(ctx)
		t.Skip("the test database user cannot create roles")
	}
	cleanup := func() {
		conn.Exec(ctx, `drop database if exists `+nosuDB+` with (force)`)
		rows, _ := conn.Query(ctx, `select r.rolname from pg_auth_members m join pg_roles r on r.oid = m.roleid
			join pg_roles u on u.oid = m.member where u.rolname = $1`, nosuRole)
		names, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, n := range names {
			conn.Exec(ctx, `drop role if exists `+pgx.Identifier{n}.Sanitize())
		}
		conn.Exec(ctx, `drop role if exists `+nosuRole)
	}
	cleanup()
	b := make([]byte, 16)
	rand.Read(b)
	pw := hex.EncodeToString(b)
	for _, q := range []string{
		fmt.Sprintf(`create role %s login password '%s' nosuperuser nobypassrls createrole`, nosuRole, pw),
		fmt.Sprintf(`create database %s owner %s`, nosuDB, nosuRole),
	} {
		if _, err := conn.Exec(ctx, q); err != nil {
			conn.Close(ctx)
			t.Fatalf("%s: %v", q[:30], err)
		}
	}
	t.Cleanup(func() { cleanup(); conn.Close(ctx) })
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(nosuRole, pw)
	u.Path = "/" + nosuDB
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestSeedAsNonSuperuser(t *testing.T) {
	ctx := context.Background()
	pool := nonSuperuserPool(t)
	var super, bypass bool
	if err := pool.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = current_user`).Scan(&super, &bypass); err != nil {
		t.Fatal(err)
	}
	if super || bypass {
		t.Fatalf("test role must not bypass RLS (superuser=%v bypassrls=%v)", super, bypass)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := rbac.EnsureBuiltins(ctx, pool); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	st, _ := storage.New("local", cfg.DataDir, "")
	s := core.New(pool, st, cfg)
	if err := Run(ctx, s, "pw-1234567890"); err != nil {
		t.Fatalf("seed as a non-superuser: %v", err)
	}
	var orgCount int
	if err := pool.QueryRow(ctx, `select count(*) from meadow.orgs where slug = 'acme'`).Scan(&orgCount); err != nil || orgCount != 1 {
		t.Fatalf("acme org: count=%d err=%v", orgCount, err)
	}
	var wsCount int
	if err := pool.QueryRow(ctx, `select count(*) from meadow.workspaces w join meadow.orgs o on o.id = w.org_id where o.slug = 'acme'`).Scan(&wsCount); err != nil || wsCount < 3 {
		t.Fatalf("workspaces: count=%d err=%v", wsCount, err)
	}

	if err := Run(ctx, s, "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	var again int
	pool.QueryRow(ctx, `select count(*) from meadow.users where email = $1`, AdminEmail).Scan(&again)
	if again != 1 {
		t.Fatalf("second seed run created duplicate users: %d", again)
	}
}
