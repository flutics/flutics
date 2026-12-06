package bootstrap

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/testdb"
)

func TestBootstrapAdmin_idempotent(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)

	opt := Options{
		Email:     "owner@example.com",
		Password:  "long-bootstrap-password-1",
		OrgName:   "My Org",
		Workspace: "Production",
	}
	if err := Run(ctx, svc, opt); err != nil {
		t.Fatal(err)
	}
	var orgs int
	pool.QueryRow(ctx, `select count(*) from flutics.orgs where slug = 'my-org'`).Scan(&orgs)
	users, workspaces := orgCount(t, pool, "my-org", "users"), orgCount(t, pool, "my-org", "workspaces")
	if users != 1 || orgs != 1 || workspaces != 1 {
		t.Fatalf("counts users=%d orgs=%d workspaces=%d", users, orgs, workspaces)
	}
	var acme bool
	pool.QueryRow(ctx, `select exists(select 1 from flutics.orgs where slug = 'acme')`).Scan(&acme)
	if acme {
		t.Fatal("bootstrap must not create acme demo org")
	}
	if err := Run(ctx, svc, opt); err != nil {
		t.Fatal(err)
	}
	if users = orgCount(t, pool, "my-org", "users"); users != 1 {
		t.Fatalf("second bootstrap run created users: %d", users)
	}
}

func TestBootstrapAdmin_shortPasswordLeavesNoRows(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap_short_pw")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)
	opt := Options{
		Email:    "owner@example.com",
		Password: "short",
	}
	err := Run(ctx, svc, opt)
	if err == nil || err.Error() != "FLUTICS_BOOTSTRAP_ADMIN_PASSWORD must be at least 8 characters" {
		t.Fatalf("Run: %v", err)
	}
	var orgs int
	pool.QueryRow(ctx, `select count(*) from flutics.orgs where slug = 'organization'`).Scan(&orgs)
	if orgs != 0 {
		t.Fatalf("bootstrap must leave no rows on validation failure: orgs=%d", orgs)
	}
}

func TestBootstrapAdmin_reusesExistingOrg(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap_reuse_org")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)
	var orgID string
	if err := pool.QueryRow(ctx, `insert into flutics.orgs(slug, name) values ('organization', 'Organization') returning id`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	opt := Options{
		Email:     "owner@example.com",
		Password:  "long-bootstrap-password-1",
		OrgName:   "Organization",
		Workspace: "Main",
	}
	if err := Run(ctx, svc, opt); err != nil {
		t.Fatal(err)
	}
	var orgs int
	var reusedID string
	pool.QueryRow(ctx, `select count(*) from flutics.orgs where slug = 'organization'`).Scan(&orgs)
	pool.QueryRow(ctx, `select id from flutics.orgs where slug = 'organization'`).Scan(&reusedID)
	users, workspaces := orgCount(t, pool, "organization", "users"), orgCount(t, pool, "organization", "workspaces")
	if orgs != 1 || reusedID != orgID || users != 1 || workspaces != 1 {
		t.Fatalf("orgs=%d reused=%s want %s users=%d workspaces=%d", orgs, reusedID, orgID, users, workspaces)
	}
}

func TestBootstrapAdmin_skipsWithoutCredentials(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap_skip")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)
	if err := Run(ctx, svc, Options{}); err != nil {
		t.Fatal(err)
	}
	var users int
	pool.QueryRow(ctx, `select count(*) from flutics.users`).Scan(&users)
	if users != 0 {
		t.Fatalf("expected no users, got %d", users)
	}
}

// orgCount counts rows of table (users or workspaces) visible to the RLS-bound app role inside the org with slug.
func orgCount(t *testing.T, pool *pgxpool.Pool, slug, table string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var n int
	if err := tx.QueryRow(ctx, `select set_config('flutics.org_id', (select id::text from flutics.orgs where slug = $1), true)`, slug).Scan(new(string)); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `select count(*) from flutics.`+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
