package db

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMigration0062OAuthClientsPerOrgPK(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	dbName := "flutics_test_mig_0062"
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

	if err := migrateThrough(ctx, pool, "0061_roles_org_catalog.sql"); err != nil {
		t.Fatal(err)
	}
	org1 := "00000000-0000-0000-0000-000000000001"
	org2 := "00000000-0000-0000-0000-000000000044"
	cid := "https://clients.example.test/oauth/client.json"
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme','Acme','active') on conflict do nothing`, org2); err != nil {
		t.Fatal(err)
	}
	if err := migrateThrough(ctx, pool, "0062_oauth_clients_per_org.sql"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.oauth_clients (org_id, id, name, redirect_uris)
		values ($1,$2,'A',array['https://example.test/cb']), ($3,$2,'B',array['https://example.test/cb'])`, org1, cid, org2); err != nil {
		t.Fatalf("same client id per org: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.oauth_clients where id = $1`, cid).Scan(&n); err != nil || n != 2 {
		t.Fatalf("count=%d err=%v", n, err)
	}
}
