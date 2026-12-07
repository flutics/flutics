package db

import (
	"context"
	_ "embed"
	"os"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testpg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations_rollback/0055_org_groups_down.sql
var migration0055DownSQL string

func integrationAdminURL(t *testing.T) string {
	t.Helper()
	u := strings.TrimSpace(os.Getenv("FLUTICS_TEST_DATABASE_URL"))
	if u == "" {
		t.Skip("set FLUTICS_TEST_DATABASE_URL for integration migration tests")
	}
	return u
}

// freshDatabase opens a pool on a new uniquely named database that is dropped at test end.
func freshDatabase(t *testing.T, adminURL, label string) *pgxpool.Pool {
	t.Helper()
	return openPool(t, testpg.Create(t, adminURL, label))
}

func openPool(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := OpenWith(context.Background(), url, Options{MaxConns: 4, OrgIsolation: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestIntegrationMigrationsEmptyDatabase(t *testing.T) {
	admin := integrationAdminURL(t)
	pool := freshDatabase(t, admin, "flutics_mig_int_empty")
	if err := Migrate(context.Background(), pool); err != nil {
		t.Fatalf("migrate empty: %v", err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), `select count(*) from public.flutics_schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 55 {
		t.Fatalf("expected >=55 migrations applied, got %d", n)
	}
}

func seedPre0055Fixture(t *testing.T, pool *pgxpool.Pool) (orgID string) {
	t.Helper()
	ctx := context.Background()
	if err := migrateThrough(ctx, pool, "0054_org_quotas.sql"); err != nil {
		t.Fatal(err)
	}
	if err := rbac.EnsureBuiltins(org.WithSystem(ctx), pool); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select id::text from flutics.orgs limit 1`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	var wsID, userID, roleID, groupID string
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'pre55','Pre') returning id::text`, orgID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.users(org_id, email, name, password_hash, source)
		values ($1,'pre55@t.test','Pre55','x','local') returning id::text`, orgID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select id::text from flutics.roles where org_id = $1 and builtin = true limit 1`, orgID).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.groups(workspace_id, org_id, name, slug, source, external_id)
		values ($1,$2,'Sales','sales','scim','ext-pre55') returning id::text`, wsID, orgID).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.group_members(group_id, user_id, org_id) values ($1,$2,$3)`, groupID, userID, orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.role_bindings(workspace_id, org_id, role_id, subject_type, subject_id)
		values ($1,$2,$3,'user',$4)`, wsID, orgID, roleID, userID); err != nil {
		t.Fatal(err)
	}
	return orgID
}

// TestIntegrationLeaveDatabaseAtPre0055 prepares a database when FLUTICS_MIG_PREPARE_ONLY=1 (used by scripts).
func TestIntegrationLeaveDatabaseAtPre0055(t *testing.T) {
	if os.Getenv("FLUTICS_MIG_PREPARE_ONLY") != "1" {
		t.Skip("prepare-only mode not set")
	}
	admin := integrationAdminURL(t)
	dbName := strings.TrimSpace(os.Getenv("FLUTICS_MIG_DATABASE"))
	if dbName == "" {
		t.Fatal("FLUTICS_MIG_DATABASE required")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Exec(ctx, `drop database if exists `+pgx.Identifier{dbName}.Sanitize()+` with (force)`)
	_, err = conn.Exec(ctx, `create database `+pgx.Identifier{dbName}.Sanitize())
	conn.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seedPre0055Fixture(t, openPool(t, testpg.URLFor(admin, dbName)))
}

func TestIntegrationMigrationsUpgradeFromPre0055(t *testing.T) {
	ctx := context.Background()
	admin := integrationAdminURL(t)
	pool := freshDatabase(t, admin, "flutics_mig_int_upgrade")
	orgID := seedPre0055Fixture(t, pool)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate upgrade: %v", err)
	}
	var applied bool
	if err := pool.QueryRow(ctx, `select exists(select 1 from public.flutics_schema_migrations where version = '0055_org_groups.sql')`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if !applied {
		t.Fatal("0055 not recorded")
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.org_groups where org_id = $1`, orgID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("org_groups backfill: %d", n)
	}
	var rb, ag int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.role_bindings`).Scan(&rb); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from flutics.access_grants where scope_type = 'workspace'`).Scan(&ag); err != nil {
		t.Fatal(err)
	}
	if ag < rb || rb == 0 {
		t.Fatalf("access_grants backfill: role_bindings=%d access_grants=%d", rb, ag)
	}
}

func TestIntegrationMigrations0055Rollback(t *testing.T) {
	ctx := context.Background()
	admin := integrationAdminURL(t)
	pool := freshDatabase(t, admin, "flutics_mig_int_rollback")
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, migration0055DownSQL); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if _, err := pool.Exec(ctx, `delete from public.flutics_schema_migrations where version = '0055_org_groups.sql'`); err != nil {
		t.Fatal(err)
	}
	var exists bool
	pool.QueryRow(ctx, `select to_regclass('flutics.org_groups') is not null`).Scan(&exists)
	if exists {
		t.Fatal("org_groups still present after rollback")
	}
	if err := applyOneMigration(ctx, pool, "0055_org_groups.sql"); err != nil {
		t.Fatalf("re-apply 0055: %v", err)
	}
}
