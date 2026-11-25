package db_test

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestCellModeRequiresOrgOnRequestPath(t *testing.T) {
	admin, _, _ := testdb.Open(t, "orgpool_cell")
	dbname := admin.Config().ConnConfig.Database
	admin.Close()
	appURL := testdb.AppURLForDatabase(dbname)
	if appURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	p, err := db.OpenWith(context.Background(), appURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tenantCtx := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, p, tenantCtx)
	var one int
	if err := p.QueryRow(org.WithSystem(context.Background()), `select 1`).Scan(&one); err != nil {
		t.Fatalf("system ping: %v", err)
	}
	err = p.QueryRow(context.Background(), `select id from flutics.users limit 1`).Scan(&one)
	if err == nil {
		t.Fatal("expected RLS to block tenant read without org")
	}
}

func TestCellModeSystemPlusOrgSetsGUC(t *testing.T) {
	admin, _, _ := testdb.Open(t, "orgpool_sys_org")
	ctx := org.WithSystem(t.Context())
	orgID, _ := org.ParseID("00000000-0000-0000-0000-000000000099")
	if _, err := admin.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'guce2e','GUC','active') on conflict do nothing`, orgID.String()); err != nil {
		t.Fatal(err)
	}
	dbname := admin.Config().ConnConfig.Database
	admin.Close()
	appURL := testdb.AppURLForDatabase(dbname)
	if appURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	p, err := db.OpenWith(context.Background(), appURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	tenant := org.WithContext(org.WithSystem(context.Background()), orgID)
	testdb.AssertNonSuperuser(t, p, tenant)
	_, err = p.Exec(tenant, `insert into flutics.users (org_id, email, name, status, source) values ($1,'e2e@example.com','e2e','active','local')`, orgID.String())
	if err != nil {
		t.Fatalf("RLS insert with system+org ctx: %v", err)
	}
}
