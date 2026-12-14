package db

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/testpg"
)

func TestMigration0076OrgSampleStackJobsRLS(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	url := testpg.Create(t, admin, "flutics_test_mig_0076")
	pool, err := OpenWith(ctx, url, Options{MaxConns: 4, OrgIsolation: true})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if err := migrateThrough(ctx, pool, "0075_meta_accounts.sql"); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0076_org_sample_stack_jobs.sql"); err != nil {
		t.Fatal(err)
	}
	var orgID string
	if err := pool.QueryRow(ctx, `select id::text from flutics.orgs limit 1`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.org_sample_stack_jobs (org_id, status, skip_inbox)
		values ($1::uuid, 'queued', false)`, orgID); err != nil {
		t.Fatal(err)
	}
}
