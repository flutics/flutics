package core

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestSyncOIDCGroups(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sso_groups")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS", "ws-sg", owner.ID)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "u@t.test", "u", "password-123", "local", nil)
	must(t, err)
	svc.AddMember(ctx, ws.ID, u.ID, "local")
	local, _ := svc.CreateGroup(ctx, ws.ID, "Local", "", "local", nil)
	svc.AddGroupMember(ctx, ws.ID, local.ID, u.ID)

	added, removed, err := svc.SyncOIDCGroups(ctx, ws.ID, u.ID, []string{"FromIdP"})
	if err != nil || added != 1 || removed != 0 {
		t.Fatalf("first sync: added=%d removed=%d err=%v", added, removed, err)
	}
	gs, _ := svc.ListGroups(ctx, ws.ID)
	var oidcG *Group
	for _, g := range gs {
		if g.Source == "oidc" && g.Name == "FromIdP" {
			oidcG = g
			break
		}
	}
	if oidcG == nil || oidcG.ExternalID == nil || *oidcG.ExternalID != "FromIdP" {
		t.Fatalf("oidc group external_id: %+v", oidcG)
	}
	added, removed, err = svc.SyncOIDCGroups(ctx, ws.ID, u.ID, []string{"Other"})
	if err != nil || added != 1 || removed != 1 {
		t.Fatalf("swap: added=%d removed=%d err=%v", added, removed, err)
	}
	gs, _ = svc.ListGroups(ctx, ws.ID)
	for _, g := range gs {
		if g.Source == "local" {
			for _, m := range g.Members {
				if m.ID == u.ID {
					return
				}
			}
		}
	}
	t.Fatal("local group membership missing")
}

func TestSyncOIDCGroupsSkipsLocalNameCollision(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sso_groups_collision")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner4@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WSC", "ws-coll", owner.ID)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "u2@t.test", "u", "password-123", "local", nil)
	must(t, err)
	svc.AddMember(ctx, ws.ID, u.ID, "local")
	svc.CreateGroup(ctx, ws.ID, "Collide", "", "local", nil)

	added, removed, err := svc.SyncOIDCGroups(ctx, ws.ID, u.ID, []string{"Collide", "UniqueClaim"})
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 || removed != 0 {
		t.Fatalf("added=%d removed=%d", added, removed)
	}
	gs, _ := svc.ListGroups(ctx, ws.ID)
	oidcCount := 0
	for _, g := range gs {
		if g.Source == "oidc" {
			oidcCount++
			if g.ExternalID == nil || *g.ExternalID != "UniqueClaim" {
				t.Fatalf("group %+v", g)
			}
		}
	}
	if oidcCount != 1 {
		t.Fatalf("oidc groups=%d", oidcCount)
	}
}

func TestSyncOIDCGroupsPropagatesErrors(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "sso_groups_err")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner5@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WSE", "ws-err", owner.ID)
	must(t, err)
	u, err := svc.CreateUser(ctx, org, "u3@t.test", "u", "password-123", "local", nil)
	must(t, err)
	svc.AddMember(ctx, ws.ID, u.ID, "local")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _, err = svc.SyncOIDCGroups(canceled, ws.ID, u.ID, []string{"Claim"})
	if err == nil {
		t.Fatal("expected error with canceled context")
	}
}
