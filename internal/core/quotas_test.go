package core

import (
	"context"
	"testing"
)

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
