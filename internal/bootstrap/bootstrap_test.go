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
