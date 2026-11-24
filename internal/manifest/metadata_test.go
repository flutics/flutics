package manifest

import (
	"strings"
	"testing"
)

func planSQLText(t *testing.T, old, next *Manifest) string {
	t.Helper()
	n := Names{Schema: "app_meta", ExportSchema: "exports_app_meta", Role: "app_meta_rt",
		WorkspaceID: "11111111-1111-1111-1111-111111111111"}
	p := BuildPlan(old, next, n)
	var b strings.Builder
	for _, s := range p.Steps {
		for _, q := range s.SQL {
			b.WriteString(q)
			b.WriteString("\n")
		}
	}
	return b.String()
}

const metaApp = `
manifest: 1
name: Meta
slug: meta-app
tables:
  items:
    columns:
      title: { type: text, required: true }
      owner_id: { type: user, default: $user_id }
    visibility: protected
    rls:
      select: "owner_id = current_user_id()"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id()"
      delete: "owner_id = current_user_id()"
`

func TestMetadataColumnsHaveNoDefault(t *testing.T) {
	sql := planSQLText(t, nil, mustParse(t, metaApp))
	for _, col := range []string{"updated_by uuid", "deleted_at timestamptz", "deleted_by uuid"} {
		if !strings.Contains(sql, col) {
			t.Fatalf("create table is missing %q:\n%s", col, sql)
		}
	}
	// No backfill: old rows stay honestly unknown.
	if strings.Contains(sql, "deleted_at timestamptz default") || strings.Contains(sql, "deleted_by uuid default") {
		t.Fatal("archive columns must not have defaults")
	}
}

func TestPoliciesHideArchivedRows(t *testing.T) {
	sql := planSQLText(t, nil, mustParse(t, metaApp))
	for _, want := range []string{
		`create policy flutics_select on "app_meta"."items" for select using ((owner_id = current_user_id()) and deleted_at is null)`,
		`create policy flutics_delete on "app_meta"."items" for delete using ((owner_id = current_user_id()) and deleted_at is null)`,
		`create policy flutics_soft_delete on "app_meta"."items" as restrictive for update using (deleted_at is null) with check (deleted_at is null)`,
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing policy:\n%s\n\ngot:\n%s", want, sql)
		}
	}
}

// The app role keeps DELETE: it authorizes the delete, and the trigger is what
// keeps the row. Hard deletion is prevented by the trigger, not by the grant.
func TestAppRoleKeepsDeleteGrant(t *testing.T) {
	sql := planSQLText(t, nil, mustParse(t, metaApp))
	if !strings.Contains(sql, `grant select, insert, update, delete on "app_meta"."items" to "app_meta_rt"`) {
		t.Fatalf("app role must keep the delete grant:\n%s", sql)
	}
}

func TestSoftDeleteTriggerArchivesAndPassesPurge(t *testing.T) {
	sql := planSQLText(t, nil, mustParse(t, metaApp))
	if !strings.Contains(sql, "create trigger \"items_soft_delete\" before delete on \"app_meta\".\"items\"") {
		t.Fatalf("missing soft-delete trigger:\n%s", sql)
	}
	if !strings.Contains(sql, "security definer") || !strings.Contains(sql, "set search_path = pg_catalog") {
		t.Fatalf("trigger function must be a hardened security definer:\n%s", sql)
	}
	// Already-archived rows pass through so the system purge can remove them.
	if !strings.Contains(sql, "if old.deleted_at is not null then") {
		t.Fatalf("trigger must let an archived row through:\n%s", sql)
	}
}

func TestExportViewHidesArchivedRows(t *testing.T) {
	m := mustParse(t, metaApp)
	e := m.Export("items")
	if e == nil {
		t.Fatal("protected table should have a derived export")
	}
	if !strings.Contains(e.SQL, "where deleted_at is null") {
		t.Fatalf("export view leaks archived rows: %s", e.SQL)
	}
	for _, c := range e.Columns {
		if c.Name == "deleted_at" || c.Name == "deleted_by" || c.Name == "updated_by" {
			t.Fatalf("export contract changed: %s", c.Name)
		}
	}
}

func TestRepublishAddsMetadataColumns(t *testing.T) {
	old := mustParse(t, metaApp)
	next := mustParse(t, strings.Replace(metaApp, "required: true", "required: true, max_length: 100", 1))
	sql := planSQLText(t, old, next)
	if !strings.Contains(sql, `alter table if exists "app_meta"."items" no force row level security`) {
		t.Fatalf("republish must remove FORCE RLS so the security-definer archive trigger can stamp rows:\n%s", sql)
	}
	for _, col := range []string{"updated_by", "deleted_at", "deleted_by"} {
		if !strings.Contains(sql, "add column if not exists "+col) {
			t.Fatalf("republish does not add %q:\n%s", col, sql)
		}
	}
	if strings.Index(sql, "add column if not exists deleted_at") > strings.Index(sql, "create policy flutics_select") {
		t.Fatal("policies are created before the columns they reference")
	}
}

func TestForceRLSRemovedBeforeMigrationDML(t *testing.T) {
	old := mustParse(t, metaApp)
	nextSrc := strings.Replace(metaApp, "  items:\n", "  notes:\n    rename_from: items\n    migrate:\n      - update {schema}.notes set title = title\n", 1)
	plan := BuildPlan(old, mustParse(t, nextSrc), Names{
		Schema: "app_meta", ExportSchema: "exports_app_meta", Role: "app_meta_rt",
		WorkspaceID: "11111111-1111-1111-1111-111111111111",
	})
	noForce, migrate := -1, -1
	for i, step := range plan.Steps {
		switch step.Op {
		case "no_force_rls":
			noForce = i
		case "rename_table":
			migrate = i
		}
	}
	if noForce < 0 || migrate < 0 || noForce >= migrate {
		t.Fatalf("FORCE RLS must be removed before migration DML; step order: %+v", plan.Steps)
	}
}

func TestUniqueColumnsPartialOnDeletedAt(t *testing.T) {
	src := strings.Replace(metaApp, "      title: { type: text, required: true }",
		"      title: { type: text, required: true, unique: true }", 1)
	sql := planSQLText(t, nil, mustParse(t, src))
	if !strings.Contains(sql, `create unique index if not exists "items_title_key" on "app_meta"."items" ("title") where deleted_at is null`) {
		t.Fatalf("unique must be partial on deleted_at is null:\n%s", sql)
	}
	if strings.Contains(sql, `add constraint "items_title_key" unique`) {
		t.Fatal("unique must use a partial index, not a table constraint")
	}
	if !strings.Contains(sql, "indpred is null") || !strings.Contains(sql, "i.indnkeyatts = 1") || !strings.Contains(sql, "idx.constraint_name") {
		t.Fatalf("archive upgrade must replace the legacy unfiltered unique index:\n%s", sql)
	}
}

func TestArchivedRowsIndexOnEachTable(t *testing.T) {
	sql := planSQLText(t, nil, mustParse(t, metaApp))
	want := `create index if not exists "items_deleted_at_idx" on "app_meta"."items" (deleted_at) where deleted_at is not null`
	if !strings.Contains(sql, want) {
		t.Fatalf("missing archived-row index:\n%s", sql)
	}
}

func TestRenameTableDropsOldSoftDeleteTrigger(t *testing.T) {
	old := mustParse(t, metaApp)
	nextSrc := strings.Replace(metaApp, "  items:\n", "  notes:\n    rename_from: items\n", 1)
	sql := planSQLText(t, old, mustParse(t, nextSrc))
	if !strings.Contains(sql, `drop trigger if exists "items_soft_delete" on "app_meta"."notes"`) {
		t.Fatalf("rename must drop the old soft-delete trigger name:\n%s", sql)
	}
}

func TestExportArchiveFilterContractChangeDestructive(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000000"}
	baseTbl := `
manifest: 1
name: Test
slug: test-app
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`
	exp := `
exports:
  - name: items_v1
    kind: view
    visibility: protected
    sql: select id, title from items
    columns: { id: uuid, title: text }
`
	filtered := strings.Replace(exp, "from items", "from items where deleted_at is null", 1)
	old := mustParse(t, baseTbl+exp)
	next := mustParse(t, baseTbl+filtered)
	p := BuildPlan(old, next, n)
	var rep *Step
	for i := range p.Steps {
		if p.Steps[i].Op == "replace_export_view" && p.Steps[i].Target == "items_v1" {
			rep = &p.Steps[i]
			break
		}
	}
	if rep == nil || !rep.Destructive {
		t.Fatalf("adding archive filter to an export must be destructive; plan: %+v", p.Steps)
	}
}

func TestDeclaringMetadataColumnsIsRejected(t *testing.T) {
	for _, col := range []string{"updated_by", "deleted_at", "deleted_by"} {
		src := strings.Replace(metaApp, "      title: { type: text, required: true }",
			"      title: { type: text, required: true }\n      "+col+": { type: timestamp }", 1)
		if err := Validate(mustParse(t, src)); err.OK() {
			t.Fatalf("%s is added by Flutics and must be reserved", col)
		}
	}
}
