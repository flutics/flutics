package db

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMigration0035OriginWorkspaceDeleteSetNull(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	dbName := "flutics_test_mig_0035"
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

	if err := migrateThrough(ctx, pool, "0034_snowflake_oauth_pending.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID, wsID, connID string
	if err := pool.QueryRow(ctx, `insert into flutics.orgs(slug, name) values ('t35','t') returning id::text`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'ws','W') returning id::text`, orgID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.connections(origin_workspace_id, name, kind, account, oauth_client_id)
		values ($1,'c1','snowflake','acct','cid') returning id::text`, wsID).Scan(&connID); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0035_connection_origin_workspace_set_null.sql"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `delete from flutics.workspaces where id = $1`, wsID); err != nil {
		t.Fatal(err)
	}
	var origin *string
	if err := pool.QueryRow(ctx, `select origin_workspace_id::text from flutics.connections where id = $1`, connID).Scan(&origin); err != nil {
		t.Fatal(err)
	}
	if origin != nil {
		t.Fatalf("origin_workspace_id=%v want null", origin)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.connections where id = $1`, connID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("connection deleted: count=%d err=%v", n, err)
	}
}
