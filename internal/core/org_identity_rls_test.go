package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgScopedIdentityRLSIsolation(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_identity")
	cfg.Cell.Mode = true
	svc := New(pool, st, cfg)
	sys := org.WithSystem(context.Background())
	orgA := org.DefaultID
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000022")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'tenant-b','B','active') on conflict do nothing`, orgB.String()); err != nil {
		t.Fatal(err)
	}
	ctxA := org.WithContext(context.Background(), orgA)
	ctxB := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctxA)
	testdb.AssertNonSuperuser(t, pool, ctxB)

	idp := &IdPConfig{Issuer: "https://idp.example", ClientID: "c1", Enabled: true, JIT: true, SSOEmailDomains: SSOEmailDomainList{"shared.example"}}
	if err := svc.PutIdP(ctxA, "", idp); err != nil {
		t.Fatal(err)
	}
	if err := svc.PutIdP(ctxB, "", idp); err != nil {
		t.Fatal(err)
	}
	tokA, err := svc.CreateSCIMToken(ctxA, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	tokB, err := svc.CreateSCIMToken(ctxB, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if tokA == tokB {
		t.Fatal("scim tokens should differ")
	}
	gA, err := svc.CreateIdPGroup(ctxA, "Engineering", "ext-same")
	if err != nil {
		t.Fatal(err)
	}
	gB, err := svc.CreateIdPGroup(ctxB, "Engineering", "ext-same")
	if err != nil {
		t.Fatal(err)
	}
	if gA.ID == gB.ID {
		t.Fatal("idp groups should be distinct per org")
	}
	if _, err := svc.GetIdPGroup(ctxB, gA.ID); err != ErrNotFound {
		t.Fatalf("cross-org idp group: %v", err)
	}
	listB, err := svc.ListSCIMTokens(ctxB, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range listB {
		if tok.Prefix == tokA[:13] {
			t.Fatal("org B listed org A scim token prefix")
		}
	}
	orgC, _ := org.ParseID("00000000-0000-0000-0000-000000000055")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'tenant-c','C','active') on conflict do nothing`, orgC.String()); err != nil {
		t.Fatal(err)
	}
	ctxC := org.WithContext(context.Background(), orgC)
	testdb.AssertNonSuperuser(t, pool, ctxC)
	cfg.OIDCIssuer = "https://env-only.example"
	cfg.OIDCClientID = "env"
	cfg.OIDCClientSecret = "secret"
	got, err := svc.GetIdP(ctxC, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Global || got.Issuer == cfg.OIDCIssuer {
		t.Fatalf("cell mode must not fall back to env OIDC: %+v", got)
	}
	var cnt int
	if err := pool.QueryRow(ctxA, `select count(*) from flutics.idp_configs where workspace_id is null`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("org A idp count %d", cnt)
	}
	if err := pool.QueryRow(ctxB, `select count(*) from flutics.idp_configs where workspace_id is null`).Scan(&cnt); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("org B idp count %d", cnt)
	}
}

func TestSessionLookupNoBroadSelectBypass(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sess_lookup")
	svc := New(pool, st, cfg)
	ctxA := org.WithContext(context.Background(), org.DefaultID)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000033")
	sys := org.WithSystem(context.Background())
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'sess-b','Sess B','active') on conflict do nothing`, orgB.String()); err != nil {
		t.Fatal(err)
	}
	ctxB := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctxA)
	testdb.AssertNonSuperuser(t, pool, ctxB)

	u, err := svc.CreateUser(ctxA, org.DefaultID.String(), "lookup@test", "L", "correct-horse-1", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := svc.CreateSession(ctxA, u.ID, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctxB, `select set_config('flutics.session_lookup', 'on', true)`); err != nil {
		t.Fatal(err)
	}
	var otherID string
	err = pool.QueryRow(ctxB, `select id::text from flutics.users where email = $1`, u.Email).Scan(&otherID)
	if err == nil {
		t.Fatalf("wrong org should not read user via session_lookup hack")
	}
	var n int
	if err := pool.QueryRow(ctxB, `select count(*) from flutics.sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("wrong org saw %d sessions", n)
	}
	if _, err := svc.SessionByToken(ctxA, raw); err != nil {
		t.Fatalf("lookup_session_by_hash: %v", err)
	}
}
