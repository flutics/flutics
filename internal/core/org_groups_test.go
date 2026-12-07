package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgGroupsRLSIsolation(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_groups")
	cfg.Cell.Mode = true
	svc := New(pool, st, cfg)
	sys := org.WithSystem(context.Background())
	orgA := org.DefaultID
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	if _, err := pool.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'tenant-og','OG','active') on conflict do nothing`, orgB.String()); err != nil {
		t.Fatal(err)
	}
	ctxA := org.WithContext(context.Background(), orgA)
	ctxB := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctxA)
	testdb.AssertNonSuperuser(t, pool, ctxB)

	ga, err := svc.CreateOrgGroup(ctxA, "Team A", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateOrgGroup(ctxB, "Team B", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetOrgGroup(ctxB, ga.ID); err != ErrNotFound {
		t.Fatalf("cross-org read: %v", err)
	}
	listB, err := svc.ListOrgGroups(ctxB)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range listB {
		if g.ID == ga.ID {
			t.Fatal("org B listed org A group")
		}
	}
}

func TestDirectoryOrgGroupsStayDistinctByExternalID(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_groups_distinct")
	svc := New(pool, st, cfg)
	ctx := context.Background()
	oid, _ := svc.OrgID(ctx)
	var wsA, wsB string
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'a','A') returning id::text`, oid.String()).Scan(&wsA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'b','B') returning id::text`, oid.String()).Scan(&wsB); err != nil {
		t.Fatal(err)
	}
	extA, extB := "id-a", "id-b"
	g1, err := svc.CreateGroup(ctx, wsA, "Eng", "", "scim", &extA)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := svc.CreateGroup(ctx, wsB, "Eng", "", "scim", &extB)
	if err != nil {
		t.Fatal(err)
	}
	if g1.Slug != g2.Slug {
		t.Fatalf("workspace slugs differ: %q %q", g1.Slug, g2.Slug)
	}
	var ogA, ogB string
	if err := pool.QueryRow(ctx, `select id::text from flutics.org_groups where org_id = $1 and external_id = $2`, oid.String(), extA).Scan(&ogA); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `select id::text from flutics.org_groups where org_id = $1 and external_id = $2`, oid.String(), extB).Scan(&ogB); err != nil {
		t.Fatal(err)
	}
	if ogA == ogB {
		t.Fatal("distinct external ids collapsed to one org group")
	}
}

func TestSCIMWorkspaceGroupMirrorsOrgGroup(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_groups_scim")
	svc := New(pool, st, cfg)
	ctx := context.Background()
	oid, _ := svc.OrgID(ctx)
	var wsID string
	if err := pool.QueryRow(ctx, `insert into flutics.workspaces(org_id, slug, name) values ($1,'mirror','Mirror') returning id::text`, oid.String()).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	ext := "ext-mirror"
	g, err := svc.CreateGroup(ctx, wsID, "Mirror", "", "scim", &ext)
	if err != nil {
		t.Fatal(err)
	}
	var ogID string
	if err := pool.QueryRow(ctx, `select id::text from flutics.org_groups where org_id = $1 and external_id = $2`, oid.String(), ext).Scan(&ogID); err != nil {
		t.Fatalf("org group mirror missing: %v", err)
	}
	if g.Slug == "" || ogID == "" {
		t.Fatal("empty ids")
	}
}
