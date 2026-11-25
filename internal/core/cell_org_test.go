package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestEnsureDefaultWorkspace_idempotent(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_default_ws")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	oid := org.DefaultID
	ctx := org.WithContext(context.Background(), oid)
	uid, err := s.UpsertCellUser(ctx, "ws-owner@example.com", "ext-1", "owner", oid)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultWorkspace(ctx, oid, uid); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultWorkspace(ctx, oid, uid); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.workspaces where org_id = $1 and slug = 'default'`, oid.String()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("workspaces=%d", n)
	}
	if !s.CanCreateWorkspace(ctx, uid) {
		t.Fatal("owner on Default workspace should be able to create workspaces")
	}
}
