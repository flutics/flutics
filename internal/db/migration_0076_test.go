package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/flutics/flutics/internal/testpg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigration0076OrgSampleStackJobsRLS(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	url := testpg.Create(t, admin, "flutics_test_mig_0076")
	pool, err := OpenWith(ctx, url, Options{MaxConns: 4, OrgIsolation: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	if err := migrateThrough(ctx, pool, "0075_meta_accounts.sql"); err != nil {
		t.Fatal(err)
	}
	if err := applyOneMigration(ctx, pool, "0076_org_sample_stack_jobs.sql"); err != nil {
		t.Fatal(err)
	}

	var ver int
	if err := pool.QueryRow(ctx, `select current_setting('server_version_num')::int`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver < 160000 {
		t.Skip("grant ... with set true needs Postgres 16")
	}
	rb := make([]byte, 8)
	if _, err := rand.Read(rb); err != nil {
		t.Fatal(err)
	}
	mig0076RLSRole := "mig_0076_rls_" + hex.EncodeToString(rb)
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `drop owned by `+mig0076RLSRole+`; drop role if exists `+mig0076RLSRole); err != nil {
			t.Errorf("drop role %s: %v", mig0076RLSRole, err)
		}
	})
	if _, err := pool.Exec(ctx, `
		drop role if exists `+mig0076RLSRole+`;
		create role `+mig0076RLSRole+` nologin;
		grant `+mig0076RLSRole+` to current_user with set true;
		grant usage on schema flutics to `+mig0076RLSRole+`;
		grant select, insert, update on flutics.org_sample_stack_jobs to `+mig0076RLSRole+`;
		grant select on flutics.orgs to `+mig0076RLSRole+`;
	`); err != nil {
		t.Fatal(err)
	}
	var roleSuper, roleBypass bool
	if err := pool.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = $1`, mig0076RLSRole).Scan(&roleSuper, &roleBypass); err != nil {
		t.Fatal(err)
	}
	if roleSuper || roleBypass {
		t.Fatalf("RLS test role must not bypass RLS (super=%v bypass=%v)", roleSuper, roleBypass)
	}

	var org1 string
	org2 := "00000000-0000-0000-0000-000000000044"
	if err := pool.QueryRow(ctx, `select id::text from flutics.orgs limit 1`).Scan(&org1); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,'mig-0076-b','B','active') on conflict do nothing`, org2); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{org1, org2} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, o); err != nil {
			t.Fatal(err)
		}
		skip := o == org2
		if _, err := tx.Exec(ctx, `insert into flutics.org_sample_stack_jobs (org_id, status, skip_inbox)
			values ($1::uuid, 'queued', $2)`, o, skip); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local role `+mig0076RLSRole); err != nil {
		t.Fatal(err)
	}
	assertConnNonBypassRLS(t, ctx, tx)
	if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, org1); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `insert into flutics.org_sample_stack_jobs (org_id, status, skip_inbox)
		values ($1::uuid, 'queued', false)`, org1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `select count(*) from flutics.org_sample_stack_jobs where org_id = $1::uuid`, org1).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 2 {
		t.Fatalf("own-org read count %d want >=2", n)
	}
	if err := tx.QueryRow(ctx, `select count(*) from flutics.org_sample_stack_jobs where org_id = $1::uuid`, org2).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("other-org read via org1 ctx: %d rows", n)
	}
	_, err = tx.Exec(ctx, `insert into flutics.org_sample_stack_jobs (org_id, status, skip_inbox)
		values ($1::uuid, 'queued', false)`, org2)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("cross-org insert want 42501, got %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `set local role `+mig0076RLSRole); err != nil {
		t.Fatal(err)
	}
	assertConnNonBypassRLS(t, ctx, tx)
	if _, err := tx.Exec(ctx, `select set_config('flutics.org_id', '', true)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `select count(*) from flutics.org_sample_stack_jobs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("no org setting saw %d rows", n)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func assertConnNonBypassRLS(t *testing.T, ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) {
	t.Helper()
	var super, bypass bool
	if err := q.QueryRow(ctx, `select rolsuper, rolbypassrls from pg_roles where rolname = current_user`).Scan(&super, &bypass); err != nil {
		t.Fatalf("role check: %v", err)
	}
	if super || bypass {
		t.Fatalf("tests must run under a non-superuser role (super=%v bypass=%v)", super, bypass)
	}
}
