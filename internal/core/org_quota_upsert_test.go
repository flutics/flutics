package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestOrgQuotaUpsertCellUserExisting(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "org_quota_upsert")
	s := New(pool, st, cfg)
	ctx := context.Background()
	oid := insertTestOrg(t, pool, ctx, "quota-upsert")
	oidParsed, _ := org.ParseID(oid)
	octx := orgCtx(ctx, oid)
	primeTestOrg(t, s, ctx, oid)
	mustSetOrgQuota(t, s, oid, &OrgQuotaPatch{Users: int64Ptr(1)})
	u1, err := s.CreateUser(octx, oid, "handoff1@example.com", "h1", "password-123", "sso", nil)
	must(t, err)
	must(t, s.EnsureOrgMember(octx, oidParsed, u1.ID, "member"))
	u2, err := s.CreateUser(octx, oid, "handoff2@example.com", "h2", "password-123", "sso", nil)
	must(t, err)
	if _, err := s.UpsertCellUser(octx, "handoff2@example.com", "acct-2", "member", oidParsed); !isQuotaExceeded(err) {
		t.Fatalf("want quota_exceeded on upsert membership, got %v", err)
	}
}
