package db

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openMigration0049DB(t *testing.T, suffix string) (*pgxpool.Pool, context.Context) {
	t.Helper()
	ctx := context.Background()
	admin := testAdminURL(t)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	dbName := "flutics_test_mig_0049_" + suffix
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
	if err := migrateThrough(ctx, pool, "0048_users_org_email.sql"); err != nil {
		t.Fatal(err)
	}
	return pool, ctx
}

func TestMigration0049FullUUIDSchemaTwice(t *testing.T) {
	pool, ctx := openMigration0049DB(t, "schema")
	orgID, wsID, appID := seedLegacy12HexApp(t, pool, ctx)
	oldSchema := "app_abcdef012345"
	var rowSchema string
	pool.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, appID).Scan(&rowSchema)
	if rowSchema != oldSchema {
		t.Fatalf("fixture schema_name: %q", rowSchema)
	}
	if err := applyOneMigration(ctx, pool, "0049_app_schema_full_uuid.sql"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	want := "app_" + strings.ReplaceAll(appID, "-", "")
	pool.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, appID).Scan(&rowSchema)
	if rowSchema != want {
		t.Fatalf("after migration schema_name: %q want %q", rowSchema, want)
	}
	var ns bool
	pool.QueryRow(ctx, `select exists(select 1 from pg_namespace where nspname = $1)`, want).Scan(&ns)
	if !ns {
		t.Fatalf("schema %q missing", want)
	}
	pool.QueryRow(ctx, `select exists(select 1 from pg_namespace where nspname = $1)`, oldSchema).Scan(&ns)
	if ns {
		t.Fatalf("old schema still present")
	}
	var uq bool
	pool.QueryRow(ctx, `select exists(select 1 from pg_indexes where schemaname = 'flutics' and indexname = 'apps_workspace_slug_uq')`).Scan(&uq)
	if !uq {
		t.Fatal("apps_workspace_slug_uq missing")
	}
	_ = orgID
	_ = wsID
}

func seedLegacy12HexApp(t *testing.T, pool *pgxpool.Pool, ctx context.Context) (orgID, wsID, appID string) {
	t.Helper()
	if err := pool.QueryRow(ctx, `insert into flutics.orgs(slug, name) values ('m48','M') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `select set_config('flutics.org_id', $1, false)`, orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'w','W') returning id::text`, orgID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	appID = "11111111-2222-3333-4444-555555555555"
	oldSchema := "app_abcdef012345"
	if _, err := pool.Exec(ctx, `create schema `+oldSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `create schema exports_`+oldSchema); err != nil {
		t.Fatal(err)
	}
	role := oldSchema + "_rt"
	if _, err := pool.Exec(ctx, fmt.Sprintf(`drop role if exists %s`, role)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, fmt.Sprintf(`create role %s nologin`, role)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `create table `+oldSchema+`.items(id uuid primary key, name text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into `+oldSchema+`.items(id, name) values ($1,'legacy')`, appID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.apps(id, workspace_id, org_id, kind, slug, name, schema_name, content_path)
		values ($1,$2,$3,'app','crm','CRM',$4,'/apps/crm')`, appID, wsID, orgID, oldSchema); err != nil {
		t.Fatal(err)
	}
	return orgID, wsID, appID
}
