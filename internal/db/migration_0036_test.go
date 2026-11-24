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

func openMigrationTestDB(t *testing.T, suffix string) (*pgxpool.Pool, context.Context) {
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
	dbName := "meadow_test_mig_0036_" + suffix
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
	if err := migrateThrough(ctx, pool, "0035_connection_origin_workspace_set_null.sql"); err != nil {
		t.Fatal(err)
	}
	return pool, ctx
}

func TestMigration0036SingleBrand(t *testing.T) {
	pool, ctx := openMigrationTestDB(t, "single")
	var orgID, wsID string
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('s','s') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	br := `{"brand_name":"Acme","primary_color":"#aabbcc","logo_key":"branding/ws/logo"}`
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name, branding) values ($1,'one','One',$2::jsonb) returning id::text`, orgID, br).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0036_instance_branding.sql"); err != nil {
		t.Fatal(err)
	}
	var cfg []byte
	if err := pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'branding'`).Scan(&cfg); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	json.Unmarshal(cfg, &m)
	if m["company_name"] != "Acme" {
		t.Fatalf("company_name=%v", m["company_name"])
	}
	var wsBr []byte
	pool.QueryRow(ctx, `select branding from meadow.workspaces where id = $1`, wsID).Scan(&wsBr)
	var wb map[string]any
	json.Unmarshal(wsBr, &wb)
	if wb["brand_name"] != nil {
		t.Fatalf("brand_name still present: %v", wb)
	}
	if wb["accent_color"] != "#aabbcc" {
		t.Fatalf("accent=%v", wb["accent_color"])
	}
}

func TestMigration0036ConflictingBrands(t *testing.T) {
	pool, ctx := openMigrationTestDB(t, "conflict")
	var orgID string
	pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('c','c') returning id::text`).Scan(&orgID)
	if _, err := pool.Exec(ctx, `insert into meadow.workspaces(org_id, slug, name, branding) values ($1,'a','A','{"brand_name":"A","primary_color":"#111111","logo_key":"branding/a/logo"}'::jsonb), ($1,'b','B','{"brand_name":"B","primary_color":"#222222","logo_key":"branding/b/logo"}'::jsonb)`, orgID); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0036_instance_branding.sql"); err != nil {
		t.Fatal(err)
	}
	var cfg []byte
	pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'branding'`).Scan(&cfg)
	var m map[string]any
	json.Unmarshal(cfg, &m)
	if cn, _ := m["company_name"].(string); cn != "" {
		t.Fatalf("expected empty company, got %q", cn)
	}
	var logoKey string
	pool.QueryRow(ctx, `select config->>'logo_key' from meadow.instance_settings where key = 'branding'`).Scan(&logoKey)
	if logoKey == "" {
		t.Fatal("expected instance logo_key from oldest workspace")
	}
	var accentA, accentB string
	pool.QueryRow(ctx, `select branding->>'accent_color' from meadow.workspaces where slug = 'a'`).Scan(&accentA)
	pool.QueryRow(ctx, `select branding->>'accent_color' from meadow.workspaces where slug = 'b'`).Scan(&accentB)
	if accentA != "#111111" || accentB != "#222222" {
		t.Fatalf("accent colors not preserved per workspace: a=%q b=%q", accentA, accentB)
	}
}

func TestMigration0036RerunNoop(t *testing.T) {
	pool, ctx := openMigrationTestDB(t, "noop")
	var orgID string
	pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('n','n') returning id::text`).Scan(&orgID)
	pool.Exec(ctx, `insert into meadow.workspaces(org_id, slug, name, branding) values ($1,'w','W','{"brand_name":"Only"}'::jsonb)`, orgID)
	if err := applyOneMigration(ctx, pool, "0036_instance_branding.sql"); err != nil {
		t.Fatal(err)
	}
	var cfg1, cfg2 []byte
	pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'branding'`).Scan(&cfg1)
	body, err := migrationsFS.ReadFile("migrations/0036_instance_branding.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatal(err)
	}
	pool.QueryRow(ctx, `select config from meadow.instance_settings where key = 'branding'`).Scan(&cfg2)
	if string(cfg1) != string(cfg2) {
		t.Fatalf("config changed on re-run")
	}
}
