package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/testdb"
)

func TestSetSubjectRolesDualWriteOff(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "grants_off")
	cfg.GrantsV2 = config.GrantsV2Off
	svc := New(pool, st, cfg)
	ctx := context.Background()
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "grants-off@t.test", "off", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "G Off", "g-off", owner.ID)
	must(t, err)
	other, err := svc.CreateUser(ctx, org, "grants-off-co@t.test", "co", "password-123", "local", nil)
	must(t, err)
	ownerRole := svc.BuiltinRoleID(ctx, "Owner")
	member := svc.BuiltinRoleID(ctx, "Member")
	must(t, svc.AddMember(ctx, ws.ID, other.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", other.ID, []string{ownerRole}))
	must(t, svc.AddMember(ctx, ws.ID, owner.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", owner.ID, []string{member}))
	var n int
	must(t, pool.QueryRow(ctx, `select count(*) from flutics.access_grants`).Scan(&n))
	if n != 0 {
		t.Fatalf("access_grants count = %d, want 0 when FLUTICS_GRANTS_V2=off", n)
	}
}

func TestSetSubjectRolesDualWrite(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "grants_dual")
	cfg.GrantsV2 = config.GrantsV2DualWrite
	svc := New(pool, st, cfg)
	ctx := context.Background()
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "grants-on@t.test", "on", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "G On", "g-on", u.ID)
	must(t, err)
	co, err := svc.CreateUser(ctx, org, "grants-on-co@t.test", "co", "password-123", "local", nil)
	must(t, err)
	ownerRole := svc.BuiltinRoleID(ctx, "Owner")
	member := svc.BuiltinRoleID(ctx, "Member")
	must(t, svc.AddMember(ctx, ws.ID, co.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", co.ID, []string{ownerRole}))
	must(t, svc.AddMember(ctx, ws.ID, u.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{member}))
	var n int
	must(t, pool.QueryRow(ctx, `select count(*) from flutics.access_grants where scope_type = 'workspace' and subject_type = 'user' and subject_id = $1`, u.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("access_grants count = %d, want 1", n)
	}
	var rb int
	must(t, pool.QueryRow(ctx, `select count(*) from flutics.role_bindings where workspace_id = $1 and subject_id = $2`, ws.ID, u.ID).Scan(&rb))
	if rb != 1 {
		t.Fatalf("role_bindings count = %d, want 1", rb)
	}
}

func TestRemoveMemberClearsDualWrittenGrants(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "grants_remove")
	cfg.GrantsV2 = config.GrantsV2DualWrite
	svc := New(pool, st, cfg)
	ctx := context.Background()
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "grants-rm@t.test", "rm", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "G Rm", "g-rm", owner.ID)
	must(t, err)
	subject, err := svc.CreateUser(ctx, org, "grants-rm-sub@t.test", "sub", "password-123", "local", nil)
	must(t, err)
	member := svc.BuiltinRoleID(ctx, "Member")
	must(t, svc.AddMember(ctx, ws.ID, subject.ID, "local"))
	must(t, svc.SetSubjectRoles(ctx, ws.ID, "user", subject.ID, []string{member}))
	must(t, svc.RemoveMember(ctx, ws.ID, subject.ID))
	var n int
	must(t, pool.QueryRow(ctx, `select count(*) from flutics.access_grants where scope_id = $1 and subject_type = 'user' and subject_id = $2`, ws.ID, subject.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("subject access_grants count = %d after RemoveMember, want 0", n)
	}
}
