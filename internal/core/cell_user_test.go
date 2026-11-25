package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestUpsertCellUser_ownerBecomesAdmin(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "cell_user_owner")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, pool, ctx)
	uid, err := s.UpsertCellUser(ctx, "owner@example.com", "acct-1", "owner", org.DefaultID)
	if err != nil {
		t.Fatal(err)
	}
	var role string
	var admin bool
	if err := pool.QueryRow(ctx, `select role from flutics.org_members where user_id = $1`, uid).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if role != "admin" {
		t.Fatalf("role=%q want admin", role)
	}
	if err := pool.QueryRow(ctx, `select is_instance_admin from flutics.users where id = $1`, uid).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	if !admin {
		t.Fatal("owner should be instance admin")
	}
}
