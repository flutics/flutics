package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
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

func TestEnsureOrgGroupsDedupesByNameCaseInsensitive(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_groups_ensure")
	svc := New(pool, st, cfg)
	ctx := context.Background()
	orgID, err := svc.DefaultOrgID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := svc.CreateUser(ctx, orgID, "ensure-groups@t.test", "actor", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpsertOrgGroupFromDirectory(ctx, "Sales Team", "ext-12345", "scim", "ext-12345", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateOrgGroup(ctx, "Finance Approvers", ""); err != nil {
		t.Fatal(err)
	}
	var auditsBefore int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'group.create'`).Scan(&auditsBefore); err != nil {
		t.Fatal(err)
	}

	res, err := svc.EnsureOrgGroups(ctx, actor.ID, []manifest.GroupDecl{
		{Name: "sales team"},
		{Name: "Sales Team"},
		{Name: "Finance Approvers"},
		{Name: "New Manifest Group"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 1 || res.Created[0] != "New Manifest Group" {
		t.Fatalf("created %+v", res.Created)
	}
	wantExisting := map[string]bool{"sales team": true, "Sales Team": true, "Finance Approvers": true}
	for _, n := range res.Existing {
		if !wantExisting[n] {
			t.Fatalf("unexpected existing %q", n)
		}
		delete(wantExisting, n)
	}
	if len(wantExisting) != 0 {
		t.Fatalf("missing existing %+v", wantExisting)
	}
	var auditsAfter int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'group.create'`).Scan(&auditsAfter); err != nil {
		t.Fatal(err)
	}
	if auditsAfter != auditsBefore+1 {
		t.Fatalf("audit events: before=%d after=%d", auditsBefore, auditsAfter)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.org_groups where lower(name) = 'new manifest group'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("new group count=%d err=%v", n, err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from flutics.org_groups where lower(name) = 'sales team'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sales team duplicates=%d err=%v", n, err)
	}
}
