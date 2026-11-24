package core

import (
	"context"
	"testing"
)

func TestQuotaUploadCountEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	mustSetQuota(t, f.s, "app", pr.App.ID, QuotaUploadCount, 1)
	must(t, f.s.addQuotaUsage(ctx, "app", pr.App.ID, QuotaUploadCount, 1))
	if err := f.s.enforceUploadQuotas(ctx, pr.App.ID, f.wsA.ID, 1); status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
}

func TestQuotaStorageBytesEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	mustSetQuota(t, f.s, "app", pr.App.ID, QuotaStorageBytes, 10)
	if err := f.s.enforceUploadQuotas(ctx, pr.App.ID, f.wsA.ID, 100); status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
}

func TestQuotaRowsPerTableEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mustSetQuota(t, f.s, "app", "", QuotaRowsPerTable, 1)
	pr, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: RowCap
slug: row-cap
version: 1.0.0
tables:
  items:
    columns: { title: text }
    rls: {select: "true", insert: "true", update: "true", delete: "true"}
actions:
  - id: add
    kind: insert_data
    table: items
    args: {title: {}}
`)
	if err != nil {
		t.Fatal(err)
	}
	mustSetQuota(t, f.s, "app", pr.App.ID, QuotaRowsPerTable, 1)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunAction(ctx, pr.App.ID, "add", map[string]any{"title": "one"}, alice, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.RunAction(ctx, pr.App.ID, "add", map[string]any{"title": "two"}, alice, nil); status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
}

func TestQuotaAppsPerWorkspaceEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var existing int64
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.apps where workspace_id = $1 and kind = 'app'`, f.wsA.ID).Scan(&existing))
	mustSetQuota(t, f.s, "workspace", f.wsA.ID, QuotaAppsPerWorkspace, existing+1)
	_, err := f.publish(t, f.wsA, f.builder, `
manifest: 1
name: One
slug: one-app
version: 1.0.0
tables:
  t:
    columns: { x: text }
    rls: {select: "true", insert: "true", update: "true", delete: "true"}
`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.publish(t, f.wsA, f.builder, `
manifest: 1
name: Two
slug: two-app
version: 1.0.0
tables:
  t:
    columns: { x: text }
    rls: {select: "true", insert: "true", update: "true", delete: "true"}
`)
	if status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
}

func TestQuotaUsersPerWorkspaceEnforced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var members int64
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.workspace_members where workspace_id = $1`, f.wsA.ID).Scan(&members))
	mustSetQuota(t, f.s, "workspace", f.wsA.ID, QuotaUsersPerWorkspace, members)
	u, err := f.s.CreateUser(ctx, f.org, "extra@t.test", "Extra", "password-123", "local", nil)
	must(t, err)
	if err := f.s.AddMember(ctx, f.wsA.ID, u.ID, "local"); status(err) != 403 {
		t.Fatalf("want 403, got %v", err)
	}
}

func TestQuotaMCPCallsPerDay(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mustSetQuota(t, f.s, "user", f.alice.ID, QuotaMCPCallsPerDay, 1)
	if err := f.s.EnforceMCPQuota(ctx, f.alice.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.EnforceMCPQuota(ctx, f.alice.ID); status(err) != 429 {
		t.Fatalf("want 429, got %v", err)
	}
}

func mustSetQuota(t *testing.T, s *Service, scope, scopeID, metric string, limit int64) {
	if err := s.SetQuota(context.Background(), scope, scopeID, metric, limit); err != nil {
		t.Fatal(err)
	}
}
