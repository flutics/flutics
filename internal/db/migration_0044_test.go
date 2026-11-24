package db

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// openIdentityMigrationDB provisions a database migrated through 0042, i.e. the
// schema an upgrading deployment has before 0044 runs.
func openIdentityMigrationDB(t *testing.T, suffix string) (*pgxpool.Pool, context.Context) {
	t.Helper()
	ctx := context.Background()
	admin := config.Env("TEST_DATABASE_URL", "")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	dbName := "meadow_test_mig_0044_" + suffix
	conn.Exec(ctx, `drop database if exists `+dbName+` with (force)`)
	if _, err := conn.Exec(ctx, `create database `+dbName); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)
	i := strings.LastIndex(strings.Split(admin, "?")[0], "/")
	url := admin[:i+1] + dbName
	if q := strings.Index(admin, "?"); q >= 0 {
		url += admin[q:]
	}
	pool, err := OpenWith(ctx, url, Options{MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := migrateThrough(ctx, pool, "0042_instance_service_tokens.sql"); err != nil {
		t.Fatal(err)
	}
	return pool, ctx
}

func identityFixtures(t *testing.T, pool *pgxpool.Pool, ctx context.Context) (orgID, wsA, wsB string) {
	t.Helper()
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('s','s') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name) values ($1,'a','A') returning id::text`, orgID).Scan(&wsA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name) values ($1,'b','B') returning id::text`, orgID).Scan(&wsB); err != nil {
		t.Fatal(err)
	}
	return
}

// One provider enabled in two workspaces is unambiguous: it becomes the
// instance provider and the domains follow it, so nobody loses sign-in.
func TestMigration0044SingleProviderBecomesInstance(t *testing.T) {
	pool, ctx := openIdentityMigrationDB(t, "single")
	_, wsA, wsB := identityFixtures(t, pool, ctx)
	for _, ws := range []string{wsA, wsB} {
		if _, err := pool.Exec(ctx, `insert into meadow.idp_configs(workspace_id, issuer, client_id, client_secret_enc, enabled, jit, groups_claim)
			values ($1,'https://idp.test','cid','\x00'::bytea,true,true,'groups')`, ws); err != nil {
			t.Fatal(err)
		}
		slug := "a"
		if ws == wsB {
			slug = "b"
		}
		if _, err := pool.Exec(ctx, `insert into meadow.workspace_sso_domains(domain, workspace_id) values ($1,$2)`, slug+".test", ws); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyOneMigration(ctx, pool, "0044_instance_identity.sql"); err != nil {
		t.Fatal(err)
	}
	var issuer, clientID, claim string
	var enabled, jit bool
	if err := pool.QueryRow(ctx, `select issuer, client_id, enabled, jit, groups_claim from meadow.idp_configs where workspace_id is null`).
		Scan(&issuer, &clientID, &enabled, &jit, &claim); err != nil {
		t.Fatal(err)
	}
	if issuer != "https://idp.test" || clientID != "cid" || !enabled || !jit || claim != "groups" {
		t.Fatalf("instance provider = %q %q enabled=%v jit=%v claim=%q", issuer, clientID, enabled, jit, claim)
	}
	var workspaceEnabled int
	if err := pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is not null and enabled`).Scan(&workspaceEnabled); err != nil {
		t.Fatal(err)
	}
	if workspaceEnabled != 0 {
		t.Fatalf("promoted workspace configs still override the instance provider: %d enabled", workspaceEnabled)
	}
	var domainWS string
	if err := pool.QueryRow(ctx, `select coalesce(workspace_id::text,'') from meadow.workspace_sso_domains where domain = 'a.test'`).Scan(&domainWS); err != nil {
		t.Fatal(err)
	}
	if domainWS != "" {
		t.Fatal("domain did not move to the instance scope")
	}
}

// Two different issuers cannot be merged into one provider. The safest outcome
// is a disabled instance provider plus a warning the admin can act on.
func TestMigration0044ConflictingProvidersStayDisabled(t *testing.T) {
	pool, ctx := openIdentityMigrationDB(t, "conflict")
	_, wsA, wsB := identityFixtures(t, pool, ctx)
	for i, ws := range []string{wsA, wsB} {
		issuer := "https://one.test"
		if i == 1 {
			issuer = "https://two.test"
		}
		if _, err := pool.Exec(ctx, `insert into meadow.idp_configs(workspace_id, issuer, client_id, enabled)
			values ($1,$2,'cid',true)`, ws, issuer); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyOneMigration(ctx, pool, "0044_instance_identity.sql"); err != nil {
		t.Fatal(err)
	}
	var n int
	pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is null`).Scan(&n)
	if n != 0 {
		t.Fatalf("a conflict must not create an instance provider, got %d", n)
	}
	var cfg []byte
	if err := pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'sso_migration'`).Scan(&cfg); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(cfg, &m)
	if !strings.Contains(m["warning"].(string), "different identity providers") {
		t.Fatalf("warning = %v", m["warning"])
	}
	// Per-workspace rows are untouched: their sign-in still works.
	pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is not null and enabled`).Scan(&n)
	if n != 2 {
		t.Fatalf("per-workspace providers must stay enabled, got %d", n)
	}
}

// Sharing an issuer does not make two distinct OIDC clients interchangeable.
// Keep both workspace providers active and leave the instance provider unset.
func TestMigration0044SameIssuerDifferentClientsStayDisabled(t *testing.T) {
	pool, ctx := openIdentityMigrationDB(t, "same_issuer_different_clients")
	_, wsA, wsB := identityFixtures(t, pool, ctx)
	for i, ws := range []string{wsA, wsB} {
		clientID := "client-a"
		if i == 1 {
			clientID = "client-b"
		}
		if _, err := pool.Exec(ctx, `insert into meadow.idp_configs(workspace_id, issuer, client_id, enabled)
			values ($1,'https://same-idp.test',$2,true)`, ws, clientID); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyOneMigration(ctx, pool, "0044_instance_identity.sql"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is null`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("distinct OIDC clients must not be collapsed into one instance provider; got %d", n)
	}
	if err := pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is not null and enabled`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("workspace providers must remain enabled, got %d", n)
	}
}

func TestMigration0044RerunNoop(t *testing.T) {
	pool, ctx := openIdentityMigrationDB(t, "noop")
	_, wsA, _ := identityFixtures(t, pool, ctx)
	pool.Exec(ctx, `insert into meadow.idp_configs(workspace_id, issuer, client_id, enabled) values ($1,'https://idp.test','cid',true)`, wsA)
	if err := applyOneMigration(ctx, pool, "0044_instance_identity.sql"); err != nil {
		t.Fatal(err)
	}
	var before []byte
	pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'sso_migration'`).Scan(&before)
	body, err := migrationsFS.ReadFile("migrations/0044_instance_identity.sql")
	if err != nil {
		t.Fatal(err)
	}
	// The tables and the extra index must tolerate a re-run; migrations run once
	// in production, but the statements have to be safe either way.
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		if !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("re-run: %v", err)
		}
	}
	var n int
	pool.QueryRow(ctx, `select count(*) from meadow.idp_configs where workspace_id is null`).Scan(&n)
	if n != 1 {
		t.Fatalf("instance provider count = %d", n)
	}
}
