package seed

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const nosuRole, nosuDB = "flutics_test_seed_nosu", "flutics_test_seed_nosu"

func nonSuperuserPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	admin := testdb.TestDatabaseURL()
	if admin == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available (%v)", err)
	}
	var canCreate bool
	conn.QueryRow(ctx, `select rolsuper or rolcreaterole from pg_roles where rolname = current_user`).Scan(&canCreate)
	if !canCreate {
		conn.Close(ctx)
		t.Skip(testdb.NoDatabaseMsg)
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
			if strings.Contains(err.Error(), "SET ROLE") {
				t.Skip(testdb.NoDatabaseMsg)
			}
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
	acmeCtx := org.WithContext(ctx, org.DefaultID)
	var wsCount int
	if err := pool.QueryRow(acmeCtx, `select count(*) from flutics.workspaces where org_id = $1`, org.DefaultID.String()).Scan(&wsCount); err != nil || wsCount < 3 {
		t.Fatalf("workspaces: count=%d err=%v", wsCount, err)
	}

	if err := Run(ctx, s, "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	var again int
	pool.QueryRow(acmeCtx, `select count(*) from flutics.users where email = $1`, AdminEmail).Scan(&again)
	if again != 1 {
		t.Fatalf("second seed run created duplicate users: %d", again)
	}
}

func TestRunNoOpAfterLegacyAcmeOrgSeed(t *testing.T) {
	ctx := context.Background()
	pool := nonSuperuserPool(t)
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

	var acmeOrgID string
	if err := pool.QueryRow(ctx, `insert into flutics.orgs(slug, name) values ('acme', 'Acme') returning id::text`).Scan(&acmeOrgID); err != nil {
		t.Fatal(err)
	}
	oid, err := org.ParseID(acmeOrgID)
	if err != nil {
		t.Fatal(err)
	}
	acmeCtx := org.WithContext(ctx, oid)
	if err := rbac.EnsureBuiltins(acmeCtx, pool); err != nil {
		t.Fatal(err)
	}
	admin, err := s.CreateUser(acmeCtx, acmeOrgID, AdminEmail, "Robin Hayes", "pw-1234567890", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(acmeCtx, acmeOrgID, "Acme Sales", "acme-sales", admin.ID); err != nil {
		t.Fatal(err)
	}

	if err := Run(ctx, s, "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	defCtx := org.WithContext(ctx, org.DefaultID)
	var defUsers int
	if err := pool.QueryRow(defCtx, `select count(*) from flutics.users where org_id = $1`, org.DefaultID.String()).Scan(&defUsers); err != nil {
		t.Fatal(err)
	}
	if defUsers != 0 {
		t.Fatalf("new seed must not write default org when legacy Acme org exists: users=%d", defUsers)
	}
	var legacyAdmin int
	if err := pool.QueryRow(acmeCtx, `select count(*) from flutics.users where email = $1`, AdminEmail).Scan(&legacyAdmin); err != nil {
		t.Fatal(err)
	}
	if legacyAdmin != 1 {
		t.Fatalf("legacy admin: count=%d", legacyAdmin)
	}
}
