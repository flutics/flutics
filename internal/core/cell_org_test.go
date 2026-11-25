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
	testdb.AssertNonSuperuser(t, pool, ctx)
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

func TestAttachDefaultWorkspaceAdmins_healsMember(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_ws_admins")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, pool, ctx)
	oid := org.DefaultID
	uid, err := s.UpsertCellUser(ctx, "admin@example.com", "a1", "owner", oid)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureDefaultWorkspace(ctx, oid, ""); err != nil {
		t.Fatal(err)
	}
	if s.IsMember(ctx, mustDefaultWSID(t, s, ctx, oid), uid) {
		t.Fatal("want no member until attach")
	}
	if err := s.AttachDefaultWorkspaceAdmins(ctx, oid); err != nil {
		t.Fatal(err)
	}
	if !s.IsMember(ctx, mustDefaultWSID(t, s, ctx, oid), uid) {
		t.Fatal("want member after attach")
	}
}

func mustDefaultWSID(t *testing.T, s *Service, ctx context.Context, oid org.ID) string {
	t.Helper()
	var id string
	if err := s.DB.QueryRow(ctx, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`, oid.String()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
