package core

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestOrgRLSIsolation(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "org_rls")
	svc := New(pool, nil, cfg)
	ctx := context.Background()
	ctxA := org.WithContext(ctx, org.DefaultID)
	var n int
	if err := pool.QueryRow(ctxA, `select count(*) from meadow.workspaces`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000002")
	admin := org.WithContext(ctx, org.DefaultID)
	_, err := pool.Exec(admin, `insert into meadow.orgs (id, slug, name, status) values ($1,'b','B','active') on conflict do nothing`, orgB.String())
	if err != nil {
		t.Fatal(err)
	}
	ctxB := org.WithContext(ctx, orgB)
	var nb int
	pool.QueryRow(ctxB, `select count(*) from meadow.workspaces`).Scan(&nb)
	if nb != 0 {
		t.Fatalf("org B should see no workspaces, saw %d", nb)
	}
	_, err = pool.Exec(ctxB, `insert into meadow.workspaces (org_id, slug, name) values ($1,'x','X')`, orgB.String())
	if err == nil {
		t.Fatal("insert into foreign org should fail under RLS")
	}
	_ = svc
}
