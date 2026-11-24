package db

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMigration0032RenamesDuplicateConnectionNamesBeforeUniqueIndex(t *testing.T) {
	ctx := context.Background()
	admin := config.Env("TEST_DATABASE_URL", "")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	dbName := "meadow_test_mig_0032"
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

	if err := migrateThrough(ctx, pool, "0031_email.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID, wsA, wsB string
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('t','t') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name) values ($1,'ws-a','A') returning id::text`, orgID).Scan(&wsA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into meadow.workspaces(org_id, slug, name) values ($1,'ws-b','B') returning id::text`, orgID).Scan(&wsB); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{wsA, "analytics"}, {wsB, "analytics"}} {
		if _, err := pool.Exec(ctx, `insert into meadow.connections(workspace_id, name, kind, account, oauth_client_id)
			values ($1,$2,'snowflake','acct-a','cid')`, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := applyOneMigration(ctx, pool, "0032_global_connections.sql"); err != nil {
		t.Fatal(err)
	}
	var names []string
	rows, err := pool.Query(ctx, `select name from meadow.connections order by name`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names = append(names, n)
	}
	rows.Close()
	if len(names) != 2 || names[0] == names[1] {
		t.Fatalf("expected two distinct global names, got %v", names)
	}
	var aliasA, aliasB string
	if err := pool.QueryRow(ctx, `select alias from meadow.workspace_connections where workspace_id = $1`, wsA).Scan(&aliasA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select alias from meadow.workspace_connections where workspace_id = $1`, wsB).Scan(&aliasB); err != nil {
		t.Fatal(err)
	}
	if aliasA != "analytics" || aliasB != "analytics" {
		t.Fatalf("aliases should keep original names: %q %q", aliasA, aliasB)
	}
}
