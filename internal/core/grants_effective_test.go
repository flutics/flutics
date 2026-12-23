package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

func TestEffectiveReadMatchesDualWrittenGrants(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "grants_effective_read")
	cfg.GrantsV2 = config.GrantsV2DualWrite
	svc := New(pool, st, cfg)
	ctx := context.Background()
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "eff-read@t.test", "er", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "Eff", "eff-ws", u.ID)
	must(t, err)
	co, err := svc.CreateUser(ctx, org, "eff-read-co@t.test", "co", "password-123", "local", nil)
	must(t, err)
	ownerRole := svc.BuiltinRoleID(ctx, "Owner")
	member := svc.BuiltinRoleID(ctx, "Member")
	must(t, svc.AddMember(ctx, ws.ID, co.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", co.ID, []string{ownerRole}))
	must(t, svc.AddMember(ctx, ws.ID, u.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{member}))
	rbac.SetGrantsV2Mode(config.GrantsV2Off)
	legacy, err := rbac.Effective(ctx, pool, u.ID, ws.ID)
	must(t, err)
	rbac.SetGrantsV2Mode(config.GrantsV2Read)
	fromGrants, err := rbac.Effective(ctx, pool, u.ID, ws.ID)
	must(t, err)
	if !legacy.Has(rbac.AppsRead) || !fromGrants.Has(rbac.AppsRead) {
		t.Fatalf("legacy=%v grants=%v", legacy, fromGrants)
	}
	t.Cleanup(func() { rbac.SetGrantsV2Mode("") })
}
