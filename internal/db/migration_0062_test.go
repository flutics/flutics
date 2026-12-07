package db

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/testpg"
)

func TestMigration0062OAuthClientsPerOrgPK(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	url := testpg.Create(t, admin, "flutics_test_mig_0062")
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
	// FORCE RLS: each org's row is written (and read back) under that org's setting.
	for i, o := range []string{org1, org2} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) // a Fatal below must not leave the tx holding a connection
		var n int
		if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, o); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `insert into flutics.oauth_clients (org_id, id, name, redirect_uris)
			values ($1,$2,$3,array['https://example.test/cb'])`, o, cid, "client"); err != nil {
			t.Fatalf("same client id in org %d: %v", i+1, err)
		}
		if err := tx.QueryRow(ctx, `select count(*) from flutics.oauth_clients where id = $1 and org_id = $2`, cid, o).Scan(&n); err != nil || n != 1 {
			t.Fatalf("org %d count=%d err=%v", i+1, n, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
