package bootstrap

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/testdb"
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
	var users, orgs, workspaces int
	pool.QueryRow(ctx, `select count(*) from meadow.users`).Scan(&users)
	pool.QueryRow(ctx, `select count(*) from meadow.orgs`).Scan(&orgs)
	pool.QueryRow(ctx, `select count(*) from meadow.workspaces`).Scan(&workspaces)
	if users != 1 || orgs != 1 || workspaces != 1 {
		t.Fatalf("counts users=%d orgs=%d workspaces=%d", users, orgs, workspaces)
	}
	var acme bool
	pool.QueryRow(ctx, `select exists(select 1 from meadow.orgs where slug = 'acme')`).Scan(&acme)
	if acme {
		t.Fatal("bootstrap must not create acme demo org")
	}
	if err := Run(ctx, svc, opt); err != nil {
		t.Fatal(err)
	}
	pool.QueryRow(ctx, `select count(*) from meadow.users`).Scan(&users)
	if users != 1 {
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
	if err == nil || err.Error() != "MEADOW_BOOTSTRAP_ADMIN_PASSWORD must be at least 8 characters" {
		t.Fatalf("Run: %v", err)
	}
	var orgs, users int
	pool.QueryRow(ctx, `select count(*) from meadow.orgs`).Scan(&orgs)
	pool.QueryRow(ctx, `select count(*) from meadow.users`).Scan(&users)
	if orgs != 0 || users != 0 {
		t.Fatalf("bootstrap must leave no rows on validation failure: orgs=%d users=%d", orgs, users)
	}
}

func TestBootstrapAdmin_reusesExistingOrg(t *testing.T) {
	pool, cfg, store := testdb.Open(t, "bootstrap_reuse_org")
	ctx := context.Background()
	svc := core.New(pool, store, cfg)
	var orgID string
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('organization', 'Organization') returning id`).Scan(&orgID); err != nil {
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
	var orgs, users, workspaces int
	var reusedID string
	pool.QueryRow(ctx, `select count(*) from meadow.orgs`).Scan(&orgs)
	pool.QueryRow(ctx, `select id from meadow.orgs where slug = 'organization'`).Scan(&reusedID)
	pool.QueryRow(ctx, `select count(*) from meadow.users`).Scan(&users)
	pool.QueryRow(ctx, `select count(*) from meadow.workspaces`).Scan(&workspaces)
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
	pool.QueryRow(ctx, `select count(*) from meadow.users`).Scan(&users)
	if users != 0 {
		t.Fatalf("expected no users, got %d", users)
	}
}
