package core

import (
	"fmt"
	"strings"
	"testing"
)

func TestPublishMigrateDataBypassesRLS(t *testing.T) {
	f := setup(t)
	slug := "mig-rls-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Mig RLS
slug: %s
toolchain: "2026.10"
tables:
  cards:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "false"
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	v2 := fmt.Sprintf(`
manifest: 1
name: Mig RLS
slug: %s
version: 2.0.0
toolchain: "2026.10"
tables:
  secure:
    columns:
      label: { type: text, required: true }
    rls:
      select: "true"
      insert: "false"
  issues:
    rename_from: cards
    post_migrate:
      - "insert into {schema}.secure (label) values ('migrated')"
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "false"
  later:
    columns:
      note: { type: text }
    rls:
      select: "true"
      insert: "false"
queries:
  - id: secure_count
    sql: select count(*)::int as n from secure
    args: {}
`, slug)
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(v2), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", Force: true, AllowRawSQL: true,
	})
	must(t, err)
	res, err := f.s.RunQuery(ctx, pr.App.ID, "secure_count", nil, f.ident(t, f.owner, f.wsA))
	must(t, err)
	if len(res.Rows) != 1 || fmt.Sprint(res.Rows[0]["n"]) != "1" {
		t.Fatalf("expected one secure row from migrate_data, got %+v", res.Rows)
	}
}

func TestPublishRenameTableValueMappingBypassesRLS(t *testing.T) {
	f := setup(t)
	slug := "ren-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	v1 := fmt.Sprintf(`
manifest: 1
name: Ren
slug: %s
toolchain: "2026.10"
tables:
  cards:
    columns:
      title: { type: text, required: true }
      status: { type: enum, values: [backlog, next, done], default: backlog }
    rls:
      select: "true"
      insert: "true"
actions:
  - id: add
    kind: insert_data
    table: cards
    args: { title: {}, status: { optional: true } }
    rate_limit: 10000/min
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, v1)
	must(t, err)
	_, err = f.s.RunAction(ctx, pr.App.ID, "add", map[string]any{"title": "x", "status": "next"}, f.ident(t, f.owner, f.wsA), nil)
	must(t, err)

	v2 := fmt.Sprintf(`
manifest: 1
name: Ren
slug: %s
version: 2.0.0
toolchain: "2026.10"
tables:
  issues:
    rename_from: cards
    migrate:
      - "update {schema}.issues set status = 'todo' where status = 'next'"
    columns:
      title: { type: text, required: true }
      status: { type: enum, values: [backlog, todo, done], default: backlog }
    rls:
      select: "true"
      insert: "true"
`, slug)
	_, err = f.s.Publish(ctx, PublishInput{
		WorkspaceID: f.wsA.ID, ManifestYAML: []byte(v2), Bundle: []byte("x"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", Force: true, AllowRawSQL: true,
	})
	must(t, err)
}
