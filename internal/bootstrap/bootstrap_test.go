package bootstrap

import (
	"context"
	orgpkg "github.com/flutics/flutics/internal/org"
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
	pool.QueryRow(ctx, `select count(*) from flutics.orgs where name = 'My Org'`).Scan(&orgs)
	users, workspaces := orgCount(t, pool, "default", "users"), orgCount(t, pool, "default", "workspaces")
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
	if users = orgCount(t, pool, "default", "users"); users != 1 {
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
	pool.QueryRow(ctx, `select count(*) from flutics.orgs where name = 'Organization'`).Scan(&orgs)
	if orgs != 0 {
		t.Fatalf("bootstrap must leave no rows on validation failure: orgs=%d", orgs)
	}
}

// Single-tenant requests resolve to org.DefaultID, so the admin must be created there for login to see it.
func TestBootstrapAdmin_usesDefaultOrg(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap_default_org")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)
	if err := Run(ctx, svc, Options{Email: "owner@example.com", Password: "long-bootstrap-password-1", OrgName: "Organization", Workspace: "Main"}); err != nil {
		t.Fatal(err)
	}
	var orgs int
	var name string
	pool.QueryRow(ctx, `select count(*), min(name) from flutics.orgs`).Scan(&orgs, &name)
	if orgs != 1 || name != "Organization" {
		t.Fatalf("orgs=%d name=%q", orgs, name)
	}
	octx := orgpkg.WithContext(ctx, orgpkg.DefaultID)
	u, err := svc.Login(octx, "owner@example.com", "long-bootstrap-password-1")
	if err != nil || u.OrgID != orgpkg.DefaultID.String() {
		t.Fatalf("login as bootstrap admin: %v", err)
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
