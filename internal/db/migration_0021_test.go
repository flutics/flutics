package db

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMigration0021SplitsLegacyCombinedDomain(t *testing.T) {
	ctx := context.Background()
	admin := config.Env("TEST_DATABASE_URL", "")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	dbName := "meadow_test_mig_0021"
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
	defer pool.Close()

	if err := migrateThrough(ctx, pool, "0020_update_check.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID, wsID string
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('t','t') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name) values ($1,'ws','WS') returning id::text`, orgID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into meadow.workspace_sso_domains(domain, workspace_id) values ($1,$2)`, "legacy.one.test, legacy.two.test", wsID); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0021_sso_email_domains_split.sql"); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `select domain from meadow.workspace_sso_domains where workspace_id = $1 order by domain`, wsID)
	if err != nil {
		t.Fatal(err)
	}
	var doms []string
	for rows.Next() {
		var d string
		rows.Scan(&d)
		doms = append(doms, d)
	}
	rows.Close()
	if len(doms) != 2 || doms[0] != "legacy.one.test" || doms[1] != "legacy.two.test" {
		t.Fatalf("got %v", doms)
	}
}
