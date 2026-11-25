package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOrgQuotaWorkspacesEnforced(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_quota_ws")
	s := New(pool, st, cfg)
	ctx := context.Background()
	oid := insertTestOrg(t, pool, ctx, "quota-ws")
	octx := orgCtx(ctx, oid)
	mustSetOrgQuota(t, s, oid, &OrgQuotaPatch{Workspaces: int64Ptr(1)})
	owner, err := s.CreateUser(octx, oid, "o@example.com", "o", "password-123", "local", nil)
	must(t, err)
	if _, err := s.CreateWorkspace(octx, oid, "One", "ws-one", owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(octx, oid, "Two", "ws-two", owner.ID); err == nil {
		t.Fatal("expected workspace quota")
	} else if !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
}

func TestOrgQuotaAppsEnforced(t *testing.T) {
	f := setup(t)
	mustSetOrgQuota(t, f.s, f.org, &OrgQuotaPatch{Apps: int64Ptr(1)})
	appYAML := `
manifest: 1
name: One
slug: one-org-app
version: 1.0.0
tables:
  t:
    columns: { x: text }
    rls: {select: "true", insert: "true", update: "true", delete: "true"}
`
	if _, err := f.publish(t, f.wsA, f.builder, appYAML); err != nil {
		t.Fatal(err)
	}
	appYAML2 := `
manifest: 1
name: Two
slug: two-org-app
version: 1.0.0
tables:
  t:
    columns: { x: text }
    rls: {select: "true", insert: "true", update: "true", delete: "true"}
`
	if _, err := f.publish(t, f.wsA, f.builder, appYAML2); err == nil {
		t.Fatal("expected app quota")
	} else if !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
}

func TestOrgQuotaDirectoryInvitePath(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_quota_invite")
	s := New(pool, st, cfg)
	ctx := context.Background()
	oid := insertTestOrg(t, pool, ctx, "quota-invite")
	oidParsed, _ := org.ParseID(oid)
	octx := orgCtx(ctx, oid)
	mustSetOrgQuota(t, s, oid, &OrgQuotaPatch{Users: int64Ptr(1)})
	u1, err := s.CreateUser(octx, oid, "inv1@example.com", "inv1", "password-123", "invite", nil)
	must(t, err)
	must(t, s.EnsureOrgMember(octx, oidParsed, u1.ID, "member"))
	u2, err := s.CreateUser(octx, oid, "inv2@example.com", "inv2", "password-123", "invite", nil)
	must(t, err)
	if err := s.EnsureOrgMember(octx, oidParsed, u2.ID, "member"); err == nil {
		t.Fatal("expected invite path quota")
	} else if !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
}

func TestOrgQuotaUsersEnforced(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_quota_users")
	s := New(pool, st, cfg)
	ctx := context.Background()
	oid := insertTestOrg(t, pool, ctx, "quota-users")
	oidParsed, _ := org.ParseID(oid)
	octx := orgCtx(ctx, oid)
	mustSetOrgQuota(t, s, oid, &OrgQuotaPatch{Users: int64Ptr(1)})
	u1, err := s.CreateUser(octx, oid, "u1@example.com", "u1", "password-123", "local", nil)
	must(t, err)
	must(t, s.EnsureOrgMember(octx, oidParsed, u1.ID, "member"))
	u2, err := s.CreateUser(octx, oid, "u2@example.com", "u2", "password-123", "local", nil)
	must(t, err)
	if err := s.EnsureOrgMember(octx, oidParsed, u2.ID, "member"); err == nil {
		t.Fatal("expected user quota")
	} else if !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
}

func TestOrgQuotaStorageEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mustSetOrgQuota(t, f.s, f.org, &OrgQuotaPatch{StorageBytes: int64Ptr(100)})
	pr, err := f.publish(t, f.wsA, f.builder, notesApp)
	must(t, err)
	if err := f.s.enforceUploadQuotas(ctx, pr.App.ID, f.wsA.ID, 60); err != nil {
		t.Fatal(err)
	}
	must(t, f.s.addQuotaUsage(ctx, "app", pr.App.ID, QuotaStorageBytes, 60))
	if err := f.s.enforceUploadQuotas(ctx, pr.App.ID, f.wsA.ID, 50); !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
}

func TestOrgQuotaIsolation(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_quota_iso")
	s := New(pool, st, cfg)
	ctx := context.Background()
	oidA := insertTestOrg(t, pool, ctx, "iso-a")
	oidB := insertTestOrg(t, pool, ctx, "iso-b")
	ctxA := orgCtx(ctx, oidA)
	ctxB := orgCtx(ctx, oidB)
	mustSetOrgQuota(t, s, oidA, &OrgQuotaPatch{Workspaces: int64Ptr(1)})
	primeTestOrg(t, s, ctx, oidB)
	ownerA, err := s.CreateUser(ctxA, oidA, "a@example.com", "a", "password-123", "local", nil)
	must(t, err)
	if _, err := s.CreateWorkspace(ctxA, oidA, "A1", "ws-iso-a1", ownerA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkspace(ctxA, oidA, "A2", "ws-iso-a2", ownerA.ID); err == nil {
		t.Fatal("org A should be capped")
	}
	ownerB, err := s.CreateUser(ctxB, oidB, "b@example.com", "b", "password-123", "local", nil)
	must(t, err)
	if _, err := s.CreateWorkspace(ctxB, oidB, "B1", "ws-iso-b1", ownerB.ID); err != nil {
		t.Fatalf("org B unaffected: %v", err)
	}
}

func orgCtx(ctx context.Context, orgID string) context.Context {
	oid, err := org.ParseID(orgID)
	if err != nil {
		panic(err)
	}
	return org.WithContext(ctx, oid)
}

func insertTestOrg(t *testing.T, pool *pgxpool.Pool, ctx context.Context, slug string) string {
	t.Helper()
	id := uuid.New().String()
	if _, err := pool.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,$2,$3,'active')`, id, slug, slug); err != nil {
		t.Fatal(err)
	}
	return id
}

func mustSetOrgQuota(t *testing.T, s *Service, orgID string, p *OrgQuotaPatch) {
	t.Helper()
	primeTestOrg(t, s, context.Background(), orgID)
	must(t, s.PatchOrgQuotaLimits(context.Background(), orgID, *p))
}

func primeTestOrg(t *testing.T, s *Service, ctx context.Context, orgID string) {
	t.Helper()
	oid, err := org.ParseID(orgID)
	must(t, err)
	must(t, rbac.EnsureBuiltins(org.WithContext(ctx, oid), s.DB))
	must(t, s.EnsureOrgQuotas(ctx, orgID))
}

func int64Ptr(n int64) *int64 { return &n }

func isQuotaExceeded(err error) bool {
	if ce, ok := AsError(err); ok {
		return ce.Code == "quota_exceeded"
	}
	return false
}
