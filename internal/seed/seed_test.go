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

// nonSuperuserPool returns a pool on a fresh database owned by a role like the
// one managed Postgres hands out (Render, RDS, Cloud SQL): LOGIN CREATEROLE,
// but NOSUPERUSER and NOBYPASSRLS, so FORCE ROW LEVEL SECURITY applies to it.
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
		// App roles the seed created (granted to the role that created them).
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

func seededCounts(t *testing.T, s *core.Service) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, tb := range seededTables {
		var n int
		if err := s.DB.QueryRow(context.Background(), `select count(*) from `+schemaOf(context.Background(), s, tb.app)+`.`+tb.table).Scan(&n); err != nil {
			t.Fatalf("%s.%s: %v", tb.app, tb.table, err)
		}
		out[tb.app+"."+tb.table] = n
	}
	return out
}

// The seed must work on managed Postgres, where the database user is neither
// superuser nor BYPASSRLS and the apps' FORCE ROW LEVEL SECURITY policies apply.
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
	if err := Run(ctx, s, "../../examples", "pw-1234567890"); err != nil {
		t.Fatalf("seed as a non-superuser: %v", err)
	}
	first := seededCounts(t, s)
	for k, n := range first {
		if n == 0 {
			t.Errorf("%s: no seeded rows", k)
		}
	}

	// RLS really applies to this role: an insert without the request claims fails.
	if _, err := pool.Exec(ctx, `insert into `+schemaOf(ctx, s, "sales-crm")+`.companies(name) values ('No claims')`); err == nil {
		t.Fatal("insert without claims passed; the test role bypasses RLS")
	}

	// Seeded rows carry the user they are attributed to.
	var owner string
	pool.QueryRow(ctx, `select u.email from `+schemaOf(ctx, s, "sales-crm")+`.companies c join meadow.users u on u.id = c.created_by where c.name = 'Northwind Traders'`).Scan(&owner)
	if owner != "sam@acme.test" {
		t.Fatalf("Northwind Traders created_by = %q, want sam@acme.test", owner)
	}

	// Running again changes nothing.
	if err := Run(ctx, s, "../../examples", "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	if again := seededCounts(t, s); fmt.Sprint(again) != fmt.Sprint(first) {
		t.Fatalf("second run changed rows: %v -> %v", first, again)
	}

	// A seed that stopped after publishing the apps (rows missing) is completed.
	for _, tb := range seededTables {
		if _, err := pool.Exec(ctx, `truncate `+schemaOf(ctx, s, tb.app)+`.`+tb.table+` cascade`); err != nil {
			t.Fatal(err)
		}
	}
	if err := Run(ctx, s, "../../examples", "pw-1234567890"); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resumed := seededCounts(t, s); fmt.Sprint(resumed) != fmt.Sprint(first) {
		t.Fatalf("resume: rows %v, want %v", resumed, first)
	}
}
