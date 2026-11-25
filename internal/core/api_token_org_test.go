package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestCreateAPITokenSetsOrgIDNonDefaultOrg(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "pat_org_id")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000066")
	sys := org.WithSystem(context.Background())
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'beta','Beta','active') on conflict (slug) do update set status='active'`, orgB.String()); err != nil {
		t.Fatal(err)
	}
	must(t, s.EnsureBuiltinsAllOrgs(sys))

	ctx := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctx)
	u, err := s.CreateUser(ctx, orgB.String(), "pat@example.com", "U", "correct-horse-1", "local", nil)
	must(t, err)
	must(t, s.EnsureDefaultWorkspace(ctx, orgB, u.ID))
	ws, err := s.GetWorkspace(ctx, "default")
	must(t, err)

	_, tok, err := s.CreateAPIToken(ctx, u.ID, ws.ID, "beta-pat", []string{"apps:read"}, 0)
	must(t, err)
	var got string
	if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.api_tokens where id = $1`, tok.ID).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != orgB.String() {
		t.Fatalf("org_id: got %s want %s", got, orgB.String())
	}
}
