package core

import (
	"context"
	"testing"
)

func TestUserQuotaScopedToWorkspace(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.s.SetWorkspaceQuota(ctx, f.wsA.ID, "user", f.alice.ID, QuotaQueriesPerMinute, 3); err != nil {
		t.Fatal(err)
	}
	wsA := f.s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: f.wsA.ID, UserID: f.alice.ID}, QuotaQueriesPerMinute)
	wsB := f.s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: f.wsB.ID, UserID: f.alice.ID}, QuotaQueriesPerMinute)
	if wsA != 3 {
		t.Fatalf("ws A: want 3 got %d", wsA)
	}
	if wsB == 3 {
		t.Fatalf("ws B must not inherit ws A user quota (got %d)", wsB)
	}
}

func TestWorkspaceQuotaLocalDoesNotOverwriteInstanceRow(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.s.SetQuota(ctx, "workspace", f.wsA.ID, QuotaActionsPerMinute, 40); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetWorkspaceQuota(ctx, f.wsA.ID, "workspace", f.wsA.ID, QuotaActionsPerMinute, 10); err != nil {
		t.Fatal(err)
	}
	var inst, local int64
	must(t, f.s.DB.QueryRow(ctx, `select limit_value from flutics.quotas where scope = 'workspace' and scope_id = $1 and metric = $2`,
		f.wsA.ID, QuotaActionsPerMinute).Scan(&inst))
	must(t, f.s.DB.QueryRow(ctx, `select limit_value from flutics.quotas where scope = 'workspace' and scope_id = $1 and metric = $2`,
		quotaWorkspaceLocalID(f.wsA.ID), QuotaActionsPerMinute).Scan(&local))
	if inst != 40 || local != 10 {
		t.Fatalf("instance=%d local=%d", inst, local)
	}
	lim := f.s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: f.wsA.ID}, QuotaActionsPerMinute)
	if lim != 10 {
		t.Fatalf("effective want 10 got %d", lim)
	}
	if err := f.s.SetWorkspaceQuota(ctx, f.wsA.ID, "workspace", f.wsA.ID, QuotaActionsPerMinute, 50); status(err) == 0 {
		t.Fatal("workspace admin must not set above instance ceiling")
	}
}

func TestListWorkspaceQuotasFiltersRows(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mustSetQuota(t, f.s, "workspace", f.wsB.ID, QuotaQueriesPerMinute, 99)
	if err := f.s.SetWorkspaceQuota(ctx, f.wsA.ID, "user", f.alice.ID, QuotaQueriesPerMinute, 2); err != nil {
		t.Fatal(err)
	}
	items, err := f.s.ListWorkspaceQuotas(ctx, f.wsA.ID, nil)
	must(t, err)
	for _, it := range items {
		if it["scope_id"] == f.wsB.ID {
			t.Fatalf("listed other workspace row: %#v", it)
		}
	}
	var found bool
	for _, it := range items {
		if it["scope"] == "user" && it["scope_id"] == f.alice.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("expected ws A user quota in list")
	}
}

func TestEffectiveQuotaCapByParent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if err := f.s.SetQuota(ctx, "platform", "", QuotaQueriesPerMinute, 100); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetQuota(ctx, "workspace", f.wsA.ID, QuotaQueriesPerMinute, 10); err != nil {
		t.Fatal(err)
	}
	lim := f.s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: f.wsA.ID}, QuotaQueriesPerMinute)
	if lim != 10 {
		t.Fatalf("want 10 got %d", lim)
	}
}
