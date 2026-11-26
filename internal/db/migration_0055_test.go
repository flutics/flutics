package db

import (
	"context"
	_ "embed"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations_rollback/0055_org_groups_down.sql
var migration0055Down string

func TestMigration0055OrgGroupsBackfillAndRollback(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	dbName := "flutics_test_mig_0055"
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

	if err := migrateThrough(ctx, pool, "0054_org_quotas.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID, wsID, userID, groupID string
	if err := pool.QueryRow(ctx, `select id::text from flutics.orgs limit 1`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'ws-mig','WS') returning id::text`, orgID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.users(org_id, email, name, password_hash, source)
		values ($1,'g@t.test','G','x','local') returning id::text`, orgID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.groups(workspace_id, org_id, name, slug, source, external_id)
		values ($1,$2,'Sales','sales','scim','ext-sales') returning id::text`, wsID, orgID).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.group_members(group_id, user_id, org_id) values ($1,$2,$3)`, groupID, userID, orgID); err != nil {
		t.Fatal(err)
	}

	if err := applyOneMigration(ctx, pool, "0055_org_groups.sql"); err != nil {
		t.Fatal(err)
	}
	var ogCount, ogmCount int
	pool.QueryRow(ctx, `select count(*) from flutics.org_groups where org_id = $1`, orgID).Scan(&ogCount)
	pool.QueryRow(ctx, `select count(*) from flutics.org_group_members ogm
		join flutics.org_groups og on og.id = ogm.group_id where og.org_id = $1`, orgID).Scan(&ogmCount)
	if ogCount != 1 || ogmCount != 1 {
		t.Fatalf("backfill: org_groups=%d members=%d want 1/1", ogCount, ogmCount)
	}

	if _, err := pool.Exec(ctx, migration0055Down); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	var exists bool
	pool.QueryRow(ctx, `select to_regclass('flutics.org_groups') is not null`).Scan(&exists)
	if exists {
		t.Fatal("org_groups still exists after rollback")
	}
	var wsGroups int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.groups where id = $1`, groupID).Scan(&wsGroups); err != nil {
		t.Fatal(err)
	}
	if wsGroups != 1 {
		t.Fatalf("workspace group missing after rollback: %d", wsGroups)
	}
}

func TestMigration0055SameWorkspaceSlugDifferentExternalID(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	dbName := "flutics_test_mig_0055_slug"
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

	if err := migrateThrough(ctx, pool, "0054_org_quotas.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID, wsA, wsB string
	if err := pool.QueryRow(ctx, `select id::text from flutics.orgs limit 1`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	for slug, dest := range map[string]*string{"ws-a": &wsA, "ws-b": &wsB} {
		if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,$2,$2) returning id::text`, orgID, slug).Scan(dest); err != nil {
			t.Fatal(err)
		}
	}
	for _, pair := range [][3]string{
		{wsA, "ext-a", "engineering"},
		{wsB, "ext-b", "engineering"},
	} {
		if _, err := pool.Exec(ctx, `insert into flutics.groups(workspace_id, org_id, name, slug, source, external_id)
			values ($1,$2,'Eng','engineering','scim',$3)`, pair[0], orgID, pair[1]); err != nil {
			t.Fatal(err)
		}
	}

	if err := applyOneMigration(ctx, pool, "0055_org_groups.sql"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.org_groups where org_id = $1`, orgID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("org_groups count: %d want 2 distinct external ids", n)
	}
}
