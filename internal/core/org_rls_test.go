package core

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestOrgRLSIsolation(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "org_rls")
	ctxA := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, pool, ctxA)
	svc := New(pool, nil, cfg)
	var n int
	if err := pool.QueryRow(ctxA, `select count(*) from meadow.workspaces`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000002")
	_, err := pool.Exec(ctxA, `insert into meadow.orgs (id, slug, name, status) values ($1,'b','B','active') on conflict do nothing`, orgB.String())
	if err != nil {
		t.Fatal(err)
	}
	ctxB := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctxB)
	var nb int
	if err := pool.QueryRow(ctxB, `select count(*) from meadow.workspaces`).Scan(&nb); err != nil {
		t.Fatal(err)
	}
	if nb != 0 {
		t.Fatalf("org B should see no workspaces, saw %d", nb)
	}
	_, err = pool.Exec(ctxA, `insert into meadow.workspaces (org_id, slug, name) values ($1,'x','X')`, orgB.String())
	if err == nil {
		t.Fatal("insert with foreign org_id should fail under RLS")
	}
	_ = svc
}
