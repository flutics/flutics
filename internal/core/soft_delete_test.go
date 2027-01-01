package core

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPurgeDeleteSQLChecksEachInboundFKSeparately(t *testing.T) {
	inbound := map[string][]inboundFK{
		"parents": {
			{childTable: "children", childCols: []string{"parent_a"}, parentCols: []string{"id"}},
			{childTable: "children", childCols: []string{"parent_b"}, parentCols: []string{"id"}},
		},
	}
	sql := purgeDeleteSQL("app_x", "parents", inbound)
	for _, want := range []string{`c."parent_a" = p."id"`, `c."parent_b" = p."id"`} {
		if got := strings.Count(sql, want); got != 2 { // once as a seed, once as a step
			t.Fatalf("%s: got %d, want 2: %s", want, got, sql)
		}
	}
}

// Soft delete: a delete archives the row, the DELETE policy authorizes it, and
// only the retention purge removes it. These tests assert RLS through
// RunAction/RunQuery, which run as the app role via SET LOCAL ROLE, so the
// policies really apply; asserting them on f.s.DB would prove nothing because
// the test connection is the flutics superuser.
const softDeleteApp = `
manifest: 1
name: Archive
slug: archive
tables:
  notes:
    columns:
      body: { type: text, required: true, max_length: 500 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id() or has_group('sales-ops')"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id() or has_group('sales-ops')"
      delete: "has_group('sales-ops')"
queries:
  - id: list_notes
    sql: select id, body from notes order by created_at
    rate_limit: 1000/min
actions:
  - id: create_note
    kind: insert_data
    table: notes
    args: { body: {} }
    rate_limit: 1000/min
  - id: update_note
    kind: merge_data
    table: notes
    args: { id: {}, body: {} }
    rate_limit: 1000/min
  - id: delete_note
    kind: delete_data
    table: notes
    args: { id: {} }
    rate_limit: 1000/min
`

func setupSoftDelete(t *testing.T) (*fixture, string) {
	t.Helper()
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, softDeleteApp)
	must(t, err)
	return f, res.App.ID
}

// notesTable returns the qualified app table, whose schema is derived from the app id.
func notesTable(t *testing.T, f *fixture, app string) string {
	t.Helper()
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, app).Scan(&schema))
	return quoteTestIdent(schema) + ".notes"
}

func quoteTestIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func createNote(t *testing.T, f *fixture, app string, alice *Identity, body string) string {
	t.Helper()
	r, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": body}, alice, nil)
	must(t, err)
	return r.Rows[0]["id"].(string)
}

// Unauthorized delete of an archived row must match a delete of a nonexistent row.
func TestSoftDeleteUnauthorizedArchivedMatchesNonexistent(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	id := createNote(t, f, app, alice, "archived")
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("archive: %v", err)
	}
	_, archivedErr := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, alice, nil)
	_, missingErr := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": "00000000-0000-4000-8000-000000000001"}, alice, nil)
	if status(archivedErr) != status(missingErr) {
		t.Fatalf("archived vs missing status: %d vs %d", status(archivedErr), status(missingErr))
	}
	if archivedErr == nil || missingErr == nil {
		t.Fatal("both deletes must fail")
	}
	if archivedErr.Error() != missingErr.Error() {
		t.Fatalf("responses must match: %q vs %q", archivedErr.Error(), missingErr.Error())
	}
}

// A user without the delete predicate cannot archive their own row: the DELETE
// policy is the authorization, and it is evaluated before the trigger runs.
func TestSoftDeleteDeniedWithoutDeletePredicate(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice := f.ident(t, f.alice, f.wsA)
	id := createNote(t, f, app, alice, "mine")

	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, alice, nil); status(err) != 403 {
		t.Fatalf("owner without the delete predicate must be refused, got %v", err)
	}
	// The row is untouched: still readable by its owner.
	q, err := f.s.RunQuery(ctx, app, "list_notes", nil, alice)
	must(t, err)
	if q.RowCount != 1 {
		t.Fatalf("refused delete must leave the row readable, got %d rows", q.RowCount)
	}
}

// A user with the delete predicate archives the row: it survives on disk with
// deleted_at/deleted_by set, and disappears from the app's reads.
func TestSoftDeleteArchivesForPermittedUser(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	id := createNote(t, f, app, alice, "doomed")

	res, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil)
	if err != nil {
		t.Fatalf("sales-ops delete must succeed, got %v", err)
	}
	if res.RowCount != 1 {
		t.Fatalf("a successful archive reports one row, got %d", res.RowCount)
	}
	q, err := f.s.RunQuery(ctx, app, "list_notes", nil, carol)
	must(t, err)
	if q.RowCount != 0 {
		t.Fatalf("archived row must not be readable, got %d rows", q.RowCount)
	}
	// The retained row is the archive: asserted as the system role.
	T := notesTable(t, f, app)
	var deletedAt, deletedBy *string
	if err := f.s.DB.QueryRow(ctx, `select deleted_at::text, deleted_by::text from `+T+` where id = $1`, id).
		Scan(&deletedAt, &deletedBy); err != nil {
		t.Fatalf("archived row must stay on disk: %v", err)
	}
	if deletedAt == nil {
		t.Fatal("deleted_at must be stamped on the archived row")
	}
	if deletedBy == nil {
		t.Fatal("deleted_by must record the acting user")
	}
}

// An ordinary update that does not touch the stamp is unaffected.
func TestSoftDeleteOrdinaryUpdateStillWorks(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice := f.ident(t, f.alice, f.wsA)
	id := createNote(t, f, app, alice, "before")
	if _, err := f.s.RunAction(ctx, app, "update_note", map[string]any{"id": id, "body": "after"}, alice, nil); err != nil {
		t.Fatalf("ordinary update must succeed, got %v", err)
	}
	q, err := f.s.RunQuery(ctx, app, "list_notes", nil, alice)
	must(t, err)
	if q.RowCount != 1 || q.Rows[0]["body"] != "after" {
		t.Fatalf("update did not apply: %+v", q.Rows)
	}
}

// The app role cannot physically remove a row: it has DELETE, but the trigger
// archives, and archived rows are outside its DELETE policy. TRUNCATE, which
// would bypass the trigger, is not granted at all.
func TestSoftDeleteAppRoleCannotHardDelete(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	id := createNote(t, f, app, alice, "keep me")

	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("archive: %v", err)
	}
	// Deleting the archived row again is a no-op: the row is outside the DELETE
	// policy, so nothing is matched, and it must still be on disk afterwards.
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("re-deleting an archived row must not hard-delete it: %v", err)
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, `select count(*) from `+notesTable(t, f, app)+` where id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("archived row must still exist, found %d", n)
	}

	// TRUNCATE is the one way to skip the trigger; the app role must not have it.
	rt, err := f.s.runtimeFor(ctx, app)
	must(t, err)
	tx, err := f.s.beginSession(ctx, rt, carol, false, 5*time.Second)
	must(t, err)
	_, err = tx.Exec(ctx, "truncate "+notesTable(t, f, app))
	tx.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("app role must not be able to truncate: %v", err)
	}

	// Nor may it set the stamp itself; only the trigger may. This targets a LIVE
	// row: an archived one is already outside the update policy, so matching
	// nothing would prove nothing.
	liveID := createNote(t, f, app, alice, "live row")
	tx2, err := f.s.beginSession(ctx, rt, carol, false, 5*time.Second)
	must(t, err)
	_, err = tx2.Exec(ctx, `update `+notesTable(t, f, app)+` set deleted_at = now() where id = $1::text::uuid`, liveID)
	tx2.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "row-level security") {
		t.Fatalf("app role must not set deleted_at directly: %v", err)
	}
}

// The purge removes rows past the workspace window and leaves fresh ones alone.
func TestDeletedPurgeRespectsWindow(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	oldID := createNote(t, f, app, alice, "old")
	freshID := createNote(t, f, app, alice, "fresh")
	for _, id := range []string{oldID, freshID} {
		if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
			t.Fatalf("archive %s: %v", id, err)
		}
	}
	// Backdate only the first row, past the 30-day default window.
	T := notesTable(t, f, app)
	if _, err := f.s.DB.Exec(ctx, `update `+T+` set deleted_at = now() - interval '31 days' where id = $1`, oldID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var oldLeft, freshLeft int
	f.s.DB.QueryRow(ctx, `select count(*) from `+T+` where id = $1`, oldID).Scan(&oldLeft)
	f.s.DB.QueryRow(ctx, `select count(*) from `+T+` where id = $1`, freshID).Scan(&freshLeft)
	if oldLeft != 0 {
		t.Fatalf("row past its window must be purged, found %d", oldLeft)
	}
	if freshLeft != 1 {
		t.Fatalf("row inside its window must survive, found %d", freshLeft)
	}
}

func TestSoftDeleteUpgradeRemovesForceRLS(t *testing.T) {
	f, app := setupSoftDelete(t)
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	T := notesTable(t, f, app)
	if _, err := f.s.DB.Exec(ctx, `alter table `+T+` force row level security`); err != nil {
		t.Fatal(err)
	}

	if _, err := f.publish(t, f.wsA, f.owner, softDeleteApp); err != nil {
		t.Fatalf("republish existing app: %v", err)
	}
	var forced bool
	if err := f.s.DB.QueryRow(ctx, `select relforcerowsecurity from pg_class where oid = $1::regclass`, T).Scan(&forced); err != nil {
		t.Fatal(err)
	}
	if forced {
		t.Fatal("republish must remove FORCE RLS from app tables")
	}

	id := createNote(t, f, app, alice, "archive after upgrade")
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("security-definer archive stamp must work after upgrade: %v", err)
	}
	var deletedAt *string
	if err := f.s.DB.QueryRow(ctx, `select deleted_at::text from `+T+` where id = $1`, id).Scan(&deletedAt); err != nil || deletedAt == nil {
		t.Fatalf("trigger must stamp deleted_at, value=%v err=%v", deletedAt, err)
	}

	liveID := createNote(t, f, app, alice, "app role remains restricted")
	rt, err := f.s.runtimeFor(ctx, app)
	must(t, err)
	tx, err := f.s.beginSession(ctx, rt, carol, false, 5*time.Second)
	must(t, err)
	_, err = tx.Exec(ctx, `update `+T+` set deleted_at = now() where id = $1::text::uuid`, liveID)
	tx.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "row-level security") {
		t.Fatalf("app role must not set deleted_at directly after upgrade: %v", err)
	}

	if _, err := f.s.DB.Exec(ctx, `update `+T+` set deleted_at = now() - interval '31 days' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("system purge must remove the archived row: %v", err)
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, `select count(*) from `+T+` where id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("expired archived row must be purged, found %d", n)
	}
}

const purgeDependencyApp = `
manifest: 1
name: Purge dependencies
slug: purge-dependencies
tables:
  parents:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
  children:
    columns:
      parent_id: { type: ref, table: parents, required: true }
      label: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`

func TestCountDeletedRowsEstimatesPurge(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	parentTable := quoteTestIdent(schema) + ".parents"
	childTable := quoteTestIdent(schema) + ".children"

	insertPair := func(title, label, age string) (string, string) {
		t.Helper()
		var parentID, childID string
		must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, title).Scan(&parentID))
		must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+` (parent_id, label) values ($1, $2) returning id`, parentID, label).Scan(&childID))
		if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - $1::interval where id = $2`, age, parentID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.DB.Exec(ctx, `update `+childTable+` set deleted_at = now() - $1::interval where id = $2`, age, childID); err != nil {
			t.Fatal(err)
		}
		return parentID, childID
	}
	oldParent, oldChild := insertPair("expired parent", "expired child", "31 days")
	freshParent, freshChild := insertPair("fresh parent", "fresh child", "2 days")

	var blockedParent string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, "blocked parent").Scan(&blockedParent))
	if _, err := f.s.DB.Exec(ctx, `insert into `+childTable+` (parent_id, label) values ($1, 'live child')`, blockedParent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - interval '40 days' where id = $1`, blockedParent); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second pass proves the first removed nothing
		counts, err := f.s.CountDeletedRows(ctx)
		must(t, err)
		got := map[string]PurgeCount{}
		for _, c := range counts {
			got[c.Workspace] = c
		}
		a, b := got[f.wsA.Slug], got[f.wsB.Slug]
		if a.Delete != 2 || a.Kept != 1 || a.Oldest == nil || time.Since(*a.Oldest).Round(24*time.Hour) != 40*24*time.Hour {
			t.Fatalf("workspace with expired rows: %+v", a)
		}
		if b.Workspace == "" || b.Delete != 0 || b.Kept != 0 || b.Oldest != nil {
			t.Fatalf("workspace without expired rows: %+v", b)
		}
	}

	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, row := range []struct {
		table string
		id    string
		want  int
	}{
		{parentTable, oldParent, 0},
		{childTable, oldChild, 0},
		{parentTable, freshParent, 1},
		{childTable, freshChild, 1},
		{parentTable, blockedParent, 1},
	} {
		var n int
		if err := f.s.DB.QueryRow(ctx, `select count(*) from `+row.table+` where id = $1`, row.id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != row.want {
			t.Fatalf("%s row %s: got count %d, want %d", row.table, row.id, n, row.want)
		}
	}
}

// A table that would hide rows is an error, and the other tables still count.
func TestCountDeletedRowsReportsUnreadableTable(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	schema := quoteTestIdent(appSchema(t, f, pr.App.ID))
	for _, stmt := range []string{
		`with p as (insert into ` + schema + `.parents (title) values ('live') returning id)
			insert into ` + schema + `.children (parent_id, label, deleted_at) select id, 'expired', now() - interval '31 days' from p`,
		`alter table ` + schema + `.parents force row level security`,
	} {
		_, err := f.s.DB.Exec(ctx, stmt)
		must(t, err)
	}
	counts, err := f.s.CountDeletedRows(ctx)
	if err == nil || !strings.Contains(err.Error(), ".parents") {
		t.Fatalf("unreadable table must be reported: %v", err)
	}
	for _, c := range counts {
		if c.Workspace == f.wsA.Slug && c.Delete == 1 {
			return
		}
	}
	t.Fatalf("other tables must still be counted: %+v", counts)
}

func TestCountDeletedRowsCellMode(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	sys := org.WithSystem(ctx)
	orgB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	if _, err := f.s.DB.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'tenant-og','OG','active') on conflict do nothing`, orgB.String()); err != nil {
		t.Fatal(err)
	}
	ctxB := org.WithContext(context.Background(), orgB)
	if _, err := f.s.DB.Exec(ctxB, `insert into flutics.workspaces (org_id, slug, name) values ($1,'og-empty','Empty')`, orgB.String()); err != nil {
		t.Fatal(err)
	}

	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	parentTable := quoteTestIdent(schema) + ".parents"
	var parentID string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, "solo").Scan(&parentID))
	if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - interval '31 days' where id = $1`, parentID); err != nil {
		t.Fatal(err)
	}

	counts, err := f.s.CountDeletedRows(ctx)
	must(t, err)
	got := map[string]int64{}
	for _, c := range counts {
		got[c.Org+"/"+c.Workspace] += c.Delete
	}
	if n, ok := got["tenant-og/og-empty"]; !ok || n != 0 {
		t.Fatalf("empty org: %v", got)
	}
	if got["default/"+f.wsA.Slug] != 1 {
		t.Fatalf("org with one expired row: %v", got)
	}
	if len(counts) != len(got) {
		t.Fatalf("a workspace was reported under more than one org: %+v", counts)
	}
}

// cellPurgeOrg is one org's copy of purgeDependencyApp with an expired and a
// newer archived row in parents.
type cellPurgeOrg struct {
	ctx            context.Context
	table          string
	expired, fresh string
}

func (o cellPurgeOrg) check(t *testing.T, f *fixture, wantExpired, wantFresh int) {
	t.Helper()
	var expired, fresh int
	must(t, f.s.DB.QueryRow(o.ctx, `select count(*) filter (where id = $1), count(*) filter (where id = $2) from `+o.table, o.expired, o.fresh).Scan(&expired, &fresh))
	if expired != wantExpired || fresh != wantFresh {
		t.Fatalf("%s: expired rows %d (want %d), newer rows %d (want %d)", o.table, expired, wantExpired, fresh, wantFresh)
	}
}

// setupCellPurge turns cell mode on and publishes the app in the default org and
// in a second one.
func setupCellPurge(t *testing.T) (f *fixture, a, b cellPurgeOrg) {
	t.Helper()
	f = setup(t)
	f.s.Cfg.Cell.Mode, f.s.Cfg.Cell.DeletedPurge = true, true
	idB, _ := org.ParseID("00000000-0000-0000-0000-000000000044")
	if _, err := f.s.DB.Exec(org.WithSystem(ctx), `insert into flutics.orgs (id, slug, name, status) values ($1,'tenant-og','OG','active')`, idB.String()); err != nil {
		t.Fatal(err)
	}
	ctxA, ctxB := org.WithContext(ctx, org.DefaultID), org.WithContext(ctx, idB)
	must(t, rbac.EnsureBuiltins(ctxB, f.s.DB))
	ownerB, err := f.s.CreateUser(ctxB, idB.String(), "og-owner@t.test", "Owner", "password-123", "local", nil)
	must(t, err)
	wsB, err := f.s.CreateWorkspace(ctxB, idB.String(), "OG WS", "og-ws", ownerB.ID)
	must(t, err)
	seed := func(ctx context.Context, ws *Workspace, owner *User) cellPurgeOrg {
		perms, err := rbac.Effective(ctx, f.s.DB, owner.ID, ws.ID)
		must(t, err)
		pr, err := f.s.Publish(ctx, PublishInput{WorkspaceID: ws.ID, ManifestYAML: []byte(purgeDependencyApp),
			Bundle: []byte("export default function App(){return null}"), ActorID: owner.ID, Perms: perms, Trigger: "test"})
		must(t, err)
		var schema string
		must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
		o := cellPurgeOrg{ctx: ctx, table: quoteTestIdent(schema) + ".parents"}
		for age, id := range map[string]*string{"31 days": &o.expired, "2 days": &o.fresh} {
			must(t, f.s.DB.QueryRow(ctx, `insert into `+o.table+` (title) values ($1) returning id`, age).Scan(id))
			if _, err := f.s.DB.Exec(ctx, `update `+o.table+` set deleted_at = now() - $1::interval where id = $2`, age, *id); err != nil {
				t.Fatal(err)
			}
		}
		return o
	}
	return f, seed(ctxA, f.wsA, f.owner), seed(ctxB, wsB, ownerB)
}

func TestPurgeDeletedRowsCellMode(t *testing.T) {
	f, a, b := setupCellPurge(t)
	must(t, f.s.PurgeDeletedRows(ctx))
	a.check(t, f, 0, 1)
	b.check(t, f, 0, 1)
}

func TestPurgeDeletedRowsCellModeOff(t *testing.T) {
	f, a, b := setupCellPurge(t)
	f.s.Cfg.Cell.DeletedPurge = false
	must(t, f.s.PurgeDeletedRows(ctx))
	a.check(t, f, 1, 1)
	b.check(t, f, 1, 1)
}

func TestPurgeDeletedRowsCellModeBrokenOrgContinues(t *testing.T) {
	// Either org may come first, so break each in turn.
	for _, broken := range []int{0, 1} {
		t.Run(strconv.Itoa(broken), func(t *testing.T) {
			f, a, b := setupCellPurge(t)
			orgs := []cellPurgeOrg{a, b}
			schema, _, _ := strings.Cut(orgs[broken].table, ".")
			for _, q := range []string{
				`create function ` + schema + `.refuse() returns trigger language plpgsql as 'begin raise exception ''refused''; end'`,
				`create trigger refuse before delete on ` + orgs[broken].table + ` for each row execute function ` + schema + `.refuse()`,
			} {
				if _, err := f.s.DB.Exec(orgs[broken].ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.s.PurgeDeletedRows(ctx); err == nil || !strings.Contains(err.Error(), "refused") {
				t.Fatalf("the broken org must be reported: %v", err)
			}
			orgs[broken].check(t, f, 1, 1)
			orgs[1-broken].check(t, f, 0, 1)
		})
	}
}

func TestDeletedPurgeDeletesRestrictedChildrenBeforeParents(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	parentTable := quoteTestIdent(schema) + ".parents"
	childTable := quoteTestIdent(schema) + ".children"

	insertPair := func(title, label, age string) (string, string) {
		t.Helper()
		var parentID, childID string
		must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, title).Scan(&parentID))
		must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+` (parent_id, label) values ($1, $2) returning id`, parentID, label).Scan(&childID))
		if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - $1::interval where id = $2`, age, parentID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.s.DB.Exec(ctx, `update `+childTable+` set deleted_at = now() - $1::interval where id = $2`, age, childID); err != nil {
			t.Fatal(err)
		}
		return parentID, childID
	}
	oldParent, oldChild := insertPair("expired parent", "expired child", "31 days")
	freshParent, freshChild := insertPair("fresh parent", "fresh child", "2 days")

	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge must delete expired restricted-FK child before parent: %v", err)
	}
	for _, row := range []struct {
		table string
		id    string
		want  int
	}{
		{parentTable, oldParent, 0},
		{childTable, oldChild, 0},
		{parentTable, freshParent, 1},
		{childTable, freshChild, 1},
	} {
		var n int
		if err := f.s.DB.QueryRow(ctx, `select count(*) from `+row.table+` where id = $1`, row.id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != row.want {
			t.Fatalf("%s row %s: got count %d, want %d", row.table, row.id, n, row.want)
		}
	}
}

func TestAppTablesReturnsCatalogErrors(t *testing.T) {
	f := setup(t)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := appTables(canceled, f.s.DB, "app_missing"); err == nil {
		t.Fatal("catalog query failure must be returned")
	}
}

func TestUpgradeArchiveDDLOldSchema(t *testing.T) {
	f, app := setupSoftDelete(t)
	schema := appSchema(t, f, app)
	downgradeArchiveSchema(t, f, schema, "notes")

	before := archiveState(t, f, schema, "notes")
	if before.columns != 0 || before.trigger || before.index || before.restrictivePolicy || before.filteredRead || !before.forceRLS {
		t.Fatalf("setup did not recreate a pre-release schema: %+v", before)
	}

	if err := f.s.UpgradeArchiveDDL(ctx, nil); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	after := archiveState(t, f, schema, "notes")
	if after.columns != 3 {
		t.Fatalf("upgrade must add updated_by/deleted_at/deleted_by to pre-release tables, got %+v", after)
	}
	if !after.trigger {
		t.Fatal("upgrade must create the archive trigger")
	}
	if !after.index {
		t.Fatal("upgrade must create the archived-row index")
	}
	if !after.restrictivePolicy || !after.filteredRead {
		t.Fatalf("upgrade must re-render the archive-aware policies, got %+v", after)
	}
	if after.forceRLS {
		t.Fatal("upgrade must remove FORCE RLS from pre-release tables")
	}

	// The migration must be safe to run on every start.
	if err := f.s.UpgradeArchiveDDL(ctx, nil); err != nil {
		t.Fatalf("second upgrade: %v", err)
	}

	// And the migrated table must actually archive a real delete.
	alice, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.carol, f.wsA)
	id := createNote(t, f, app, alice, "survives the upgrade")
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": id}, carol, nil); err != nil {
		t.Fatalf("delete through the migrated schema: %v", err)
	}
	var deletedAt *string
	if err := f.s.DB.QueryRow(ctx, `select deleted_at::text from `+notesTable(t, f, app)+` where id = $1`, id).Scan(&deletedAt); err != nil {
		t.Fatalf("archived row must stay on disk: %v", err)
	}
	if deletedAt == nil {
		t.Fatal("the migrated trigger must archive instead of physically deleting")
	}
}

// upgradeArchiveDDLContinuesPastBrokenApp: one app that cannot be upgraded is
// reported, but every other published app still gets its DDL.
func TestUpgradeArchiveDDLContinuesPastBrokenApp(t *testing.T) {
	f, app := setupSoftDelete(t)
	healthySchema := appSchema(t, f, app)
	downgradeArchiveSchema(t, f, healthySchema, "notes")

	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	brokenSchema := appSchema(t, f, pr.App.ID)
	downgradeArchiveSchema(t, f, brokenSchema, "parents")
	downgradeArchiveSchema(t, f, brokenSchema, "children")
	if _, err := f.s.DB.Exec(ctx, `update flutics.app_versions set manifest = '"not a manifest"'::jsonb where id = (select current_version_id from flutics.apps where id = $1)`, pr.App.ID); err != nil {
		t.Fatal(err)
	}

	err = f.s.UpgradeArchiveDDL(ctx, nil)
	if err == nil {
		t.Fatal("a broken app must be reported to the caller")
	}
	if !strings.Contains(err.Error(), "manifest") {
		t.Fatalf("error must name the failing app's manifest: %v", err)
	}
	if got := archiveState(t, f, healthySchema, "notes"); got.columns != 3 {
		t.Fatalf("upgrade stopped at the broken app; healthy app was not upgraded: %+v", got)
	}
}

// Instances that start together must serialize the upgrade: concurrent
// `create index if not exists` on one table collides in the catalog.
func TestUpgradeArchiveDDLTakesClusterLock(t *testing.T) {
	f, app := setupSoftDelete(t)
	downgradeArchiveSchema(t, f, appSchema(t, f, app), "notes")

	held := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	releaseLock := func() { once.Do(func() { close(release) }) }
	defer releaseLock()

	lockErr := make(chan error, 1)
	go func() {
		lockErr <- db.WithLock(ctx, f.s.DB, db.LockArchiveDDL, func(*pgxpool.Conn) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	done := make(chan error, 1)
	go func() { done <- f.s.UpgradeArchiveDDL(ctx, nil) }()
	select {
	case err := <-done:
		t.Fatalf("upgrade ran while another instance held the archive DDL lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	releaseLock()
	if err := <-lockErr; err != nil {
		t.Fatalf("release archive DDL lock: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("upgrade after lock release: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("upgrade did not run after the lock was released")
	}
}

func appSchema(t *testing.T, f *fixture, app string) string {
	t.Helper()
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, app).Scan(&schema))
	return schema
}

// downgradeArchiveSchema recreates the pre-release layout of one app table:
// FORCE RLS, no archive columns, and no archive trigger, index or policies.
// The dependent objects must go before the columns they reference.
func downgradeArchiveSchema(t *testing.T, f *fixture, schema, table string) {
	t.Helper()
	T := quoteTestIdent(schema) + "." + quoteTestIdent(table)
	for _, stmt := range []string{
		`alter table ` + T + ` force row level security`,
		fmt.Sprintf(`drop trigger if exists %s on %s`, quoteTestIdent(table+"_soft_delete"), T),
		fmt.Sprintf(`drop policy if exists flutics_soft_delete on %s`, T),
		fmt.Sprintf(`drop policy if exists flutics_delete on %s`, T),
		fmt.Sprintf(`drop policy if exists flutics_select on %s`, T),
		fmt.Sprintf(`drop index if exists %s.%s`, quoteTestIdent(schema), quoteTestIdent(table+"_deleted_at_idx")),
		`alter table ` + T + ` drop column if exists updated_by, drop column if exists deleted_at, drop column if exists deleted_by`,
	} {
		if _, err := f.s.DB.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

type archiveStateInfo struct {
	columns           int
	trigger           bool
	index             bool
	restrictivePolicy bool
	filteredRead      bool
	forceRLS          bool
}

func archiveState(t *testing.T, f *fixture, schema, table string) archiveStateInfo {
	t.Helper()
	T := quoteTestIdent(schema) + "." + quoteTestIdent(table)
	var s archiveStateInfo
	if err := f.s.DB.QueryRow(ctx, `select
		(select count(*) from pg_attribute a
			where a.attrelid = $1::regclass and a.attname in ('updated_by', 'deleted_at', 'deleted_by') and not a.attisdropped),
		exists (select 1 from pg_trigger where tgrelid = $1::regclass and tgname = $2 and not tgisinternal),
		exists (select 1 from pg_index i join pg_class c on c.oid = i.indexrelid
			where i.indrelid = $1::regclass and c.relname = $3),
		exists (select 1 from pg_policy where polrelid = $1::regclass and polname = 'flutics_soft_delete'),
		exists (select 1 from pg_policies where schemaname = $4 and tablename = $5
			and policyname = 'flutics_select' and qual like '%deleted_at%'),
		(select relforcerowsecurity from pg_class where oid = $1::regclass)`,
		T, table+"_soft_delete", table+"_deleted_at_idx", schema, table).
		Scan(&s.columns, &s.trigger, &s.index, &s.restrictivePolicy, &s.filteredRead, &s.forceRLS); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDeletedPurgeKeepsParentWithLiveChild(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	parentTable := quoteTestIdent(schema) + ".parents"
	childTable := quoteTestIdent(schema) + ".children"

	var parentID string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, "parent").Scan(&parentID))
	var childID string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+` (parent_id, label) values ($1, $2) returning id`, parentID, "live child").Scan(&childID))
	if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - interval '31 days' where id = $1`, parentID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, `select count(*) from `+parentTable+` where id = $1`, parentID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expired parent with live child must be kept, found %d", n)
	}
	_ = childID
}

func TestDeletedPurgeKeepsParentWithRetainedArchivedChild(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeDependencyApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	parentTable := quoteTestIdent(schema) + ".parents"
	childTable := quoteTestIdent(schema) + ".children"

	var parentID, childID string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+` (title) values ($1) returning id`, "parent").Scan(&parentID))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+` (parent_id, label) values ($1, $2) returning id`, parentID, "archived child").Scan(&childID))
	if _, err := f.s.DB.Exec(ctx, `update `+parentTable+` set deleted_at = now() - interval '31 days' where id = $1`, parentID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DB.Exec(ctx, `update `+childTable+` set deleted_at = now() - interval '2 days' where id = $1`, childID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var n int
	if err := f.s.DB.QueryRow(ctx, `select count(*) from `+parentTable+` where id = $1`, parentID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expired parent with retained archived child must be kept, found %d", n)
	}
}

const purgeCascadeChainApp = `
manifest: 1
name: Cascade chain
slug: cascade-chain
tables:
  parents:
    columns:
      title: { type: text, required: true }
    rls: { select: "true", insert: "true" }
  children:
    columns:
      parent_id: { type: ref, table: parents, on_delete: cascade, required: true }
    rls: { select: "true", insert: "true" }
  grandchildren:
    columns:
      child_id: { type: ref, table: children, on_delete: cascade, required: true }
    rls: { select: "true", insert: "true" }
`

const purgeCascadeRestrictApp = `
manifest: 1
name: Cascade restrict
slug: cascade-restrict
tables:
  parents:
    columns:
      title: { type: text, required: true }
    rls: { select: "true", insert: "true" }
  children:
    columns:
      parent_id: { type: ref, table: parents, on_delete: restrict, required: true }
    rls: { select: "true", insert: "true" }
  grandchildren:
    columns:
      child_id: { type: ref, table: children, on_delete: restrict, required: true }
    rls: { select: "true", insert: "true" }
`

const purgeSelfRefApp = `
manifest: 1
name: Self ref purge
slug: self-ref-purge
tables:
  nodes:
    columns:
      label: { type: text, required: true }
      parent_id: { type: ref, table: nodes, on_delete: cascade }
    rls: { select: "true", insert: "true" }
`

const purgeTwoTableCycleApp = `
manifest: 1
name: Two table cycle
slug: two-table-cycle
tables:
  a_rows:
    columns:
      label: { type: text, required: true }
      b_id: { type: ref, table: b_rows, on_delete: cascade }
    rls: { select: "true", insert: "true" }
  b_rows:
    columns:
      label: { type: text, required: true }
      a_id: { type: ref, table: a_rows, on_delete: cascade }
    rls: { select: "true", insert: "true" }
`

func publishCascadeChain(t *testing.T, f *fixture, manifestYAML string) (schema string, parentTable, childTable, grandchildTable string) {
	t.Helper()
	pr, err := f.publish(t, f.wsA, f.owner, manifestYAML)
	must(t, err)
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	q := quoteTestIdent(schema)
	return schema, q + ".parents", q + ".children", q + ".grandchildren"
}

func TestDeletedPurgeCascadeChainKeepsAllWithLiveGrandchild(t *testing.T) {
	f := setup(t)
	_, parentTable, childTable, grandchildTable := publishCascadeChain(t, f, purgeCascadeChainApp)
	var p, c, g string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+`(title) values('p') returning id`).Scan(&p))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+`(parent_id) values($1) returning id`, p).Scan(&c))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+grandchildTable+`(child_id) values($1) returning id`, c).Scan(&g))
	for _, tbl := range []string{parentTable, childTable} {
		if _, err := f.s.DB.Exec(ctx, `update `+tbl+` set deleted_at = now() - interval '31 days'`); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var liveGrand int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+grandchildTable+` where id = $1 and deleted_at is null`, g).Scan(&liveGrand))
	if liveGrand != 1 {
		t.Fatalf("live grandchild must remain, got %d", liveGrand)
	}
	for _, row := range []struct{ table, id string }{
		{parentTable, p},
		{childTable, c},
		{grandchildTable, g},
	} {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+row.table+` where id = $1`, row.id).Scan(&n))
		if n != 1 {
			t.Fatalf("%s %s: row must survive purge", row.table, row.id)
		}
	}
	counts, err := f.s.CountDeletedRows(ctx)
	must(t, err)
	var kept int64
	for _, c := range counts {
		kept += c.Kept
	}
	if kept == 0 {
		t.Fatal("count must report kept archived rows blocked by the live grandchild chain")
	}
}

func TestDeletedPurgeCascadeChainKeepsAllWithRetainedGrandchild(t *testing.T) {
	f := setup(t)
	_, parentTable, childTable, grandchildTable := publishCascadeChain(t, f, purgeCascadeChainApp)
	var p, c, g string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+`(title) values('p') returning id`).Scan(&p))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+`(parent_id) values($1) returning id`, p).Scan(&c))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+grandchildTable+`(child_id) values($1) returning id`, c).Scan(&g))
	for _, tbl := range []string{parentTable, childTable, grandchildTable} {
		age := "31 days"
		if tbl == grandchildTable {
			age = "2 days"
		}
		if _, err := f.s.DB.Exec(ctx, `update `+tbl+` set deleted_at = now() - $1::interval`, age); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, id := range []struct{ table, id string }{
		{parentTable, p},
		{childTable, c},
		{grandchildTable, g},
	} {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+id.table+` where id = $1`, id.id).Scan(&n))
		if n != 1 {
			t.Fatalf("row %s in %s must be kept", id.id, id.table)
		}
	}
}

func TestDeletedPurgeCascadeChainPurgesFullyExpired(t *testing.T) {
	f := setup(t)
	_, parentTable, childTable, grandchildTable := publishCascadeChain(t, f, purgeCascadeChainApp)
	var p, c, g string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+`(title) values('p') returning id`).Scan(&p))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+`(parent_id) values($1) returning id`, p).Scan(&c))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+grandchildTable+`(child_id) values($1) returning id`, c).Scan(&g))
	for _, tbl := range []string{parentTable, childTable, grandchildTable} {
		if _, err := f.s.DB.Exec(ctx, `update `+tbl+` set deleted_at = now() - interval '31 days'`); err != nil {
			t.Fatal(err)
		}
	}
	countsBefore, err := f.s.CountDeletedRows(ctx)
	must(t, err)
	var delBefore int64
	for _, row := range countsBefore {
		delBefore += row.Delete
	}
	if delBefore != 3 {
		t.Fatalf("count delete before purge: got %d, want 3", delBefore)
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, tbl := range []string{parentTable, childTable, grandchildTable} {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+tbl).Scan(&n))
		if n != 0 {
			t.Fatalf("%s: expected 0 rows after purge, got %d", tbl, n)
		}
	}
}

func TestDeletedPurgeRestrictChainWithLiveGrandchild(t *testing.T) {
	f := setup(t)
	_, parentTable, childTable, grandchildTable := publishCascadeChain(t, f, purgeCascadeRestrictApp)
	blockParent, blockChild, blockGrand := insertCascadeTriple(t, f, parentTable, childTable, grandchildTable)
	expParent, expChild, expGrand := insertCascadeTriple(t, f, parentTable, childTable, grandchildTable)
	for _, row := range []struct{ table, id, age string }{
		{parentTable, blockParent, "31 days"},
		{childTable, blockChild, "31 days"},
		{parentTable, expParent, "31 days"},
		{childTable, expChild, "31 days"},
		{grandchildTable, expGrand, "31 days"},
	} {
		if _, err := f.s.DB.Exec(ctx, `update `+row.table+` set deleted_at = now() - $1::interval where id = $2`, row.age, row.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("restrict purge must not fail on blocked chain: %v", err)
	}
	for _, row := range []struct {
		table, id string
		want      int
	}{
		{parentTable, blockParent, 1},
		{childTable, blockChild, 1},
		{grandchildTable, blockGrand, 1},
		{parentTable, expParent, 0},
		{childTable, expChild, 0},
		{grandchildTable, expGrand, 0},
	} {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+row.table+` where id = $1`, row.id).Scan(&n))
		if n != row.want {
			t.Fatalf("%s row %s: got %d, want %d", row.table, row.id, n, row.want)
		}
	}
}

func insertCascadeTriple(t *testing.T, f *fixture, parentTable, childTable, grandchildTable string) (p, c, g string) {
	t.Helper()
	must(t, f.s.DB.QueryRow(ctx, `insert into `+parentTable+`(title) values('x') returning id`).Scan(&p))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+childTable+`(parent_id) values($1) returning id`, p).Scan(&c))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+grandchildTable+`(child_id) values($1) returning id`, c).Scan(&g))
	return p, c, g
}

func TestDeletedPurgeSelfReferenceExpiredChain(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeSelfRefApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	nodes := quoteTestIdent(schema) + ".nodes"
	var root, child string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+nodes+`(label) values('root') returning id`).Scan(&root))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+nodes+`(label, parent_id) values('child', $1) returning id`, root).Scan(&child))
	for _, id := range []string{root, child} {
		if _, err := f.s.DB.Exec(ctx, `update `+nodes+` set deleted_at = now() - interval '31 days' where id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+nodes).Scan(&n))
	if n != 0 {
		t.Fatalf("expired self-referencing chain should purge, got %d rows", n)
	}
}

// root <- mid <- leaf: purging root would cascade over the expired mid onto the live leaf.
func TestDeletedPurgeCycleKeepsLiveRow(t *testing.T) {
	f := setup(t)
	for name, tc := range map[string]struct {
		app    string
		tables [3]string
		refs   [3]string
	}{
		"self":      {purgeSelfRefApp, [3]string{"nodes", "nodes", "nodes"}, [3]string{"", "parent_id", "parent_id"}},
		"two-table": {purgeTwoTableCycleApp, [3]string{"a_rows", "b_rows", "a_rows"}, [3]string{"", "a_id", "b_id"}},
	} {
		t.Run(name, func(t *testing.T) {
			pr, err := f.publish(t, f.wsA, f.owner, tc.app)
			must(t, err)
			var schema, parent string
			must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
			for i, table := range tc.tables {
				tbl := quoteTestIdent(schema) + "." + table
				sql, args := `insert into `+tbl+`(label) values('n') returning id`, []any{}
				if i > 0 {
					sql, args = `insert into `+tbl+`(label, `+tc.refs[i]+`) values('n', $1) returning id`, []any{parent}
				}
				must(t, f.s.DB.QueryRow(ctx, sql, args...).Scan(&parent))
				if i < 2 {
					_, err := f.s.DB.Exec(ctx, `update `+tbl+` set deleted_at = now() - interval '31 days' where id = $1`, parent)
					must(t, err)
				}
			}
			counts, err := f.s.CountDeletedRows(ctx)
			must(t, err)
			var del int64
			for _, c := range counts {
				del += c.Delete
			}
			must(t, f.s.PurgeDeletedRows(ctx))
			var live, archived int
			for _, table := range slices.Compact(slices.Sorted(slices.Values(tc.tables[:]))) {
				var l, a int
				must(t, f.s.DB.QueryRow(ctx, `select count(*) filter (where deleted_at is null), count(deleted_at) from `+quoteTestIdent(schema)+"."+table).Scan(&l, &a))
				live, archived = live+l, archived+a
			}
			if del != 0 || live != 1 || archived != 2 {
				t.Fatalf("would delete %d, live %d, archived %d; want 0, 1, 2", del, live, archived)
			}
		})
	}
}

func TestDeletedPurgeTwoTableCycleExpired(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeTwoTableCycleApp)
	must(t, err)
	var schema string
	must(t, f.s.DB.QueryRow(ctx, `select schema_name from flutics.apps where id = $1`, pr.App.ID).Scan(&schema))
	q := quoteTestIdent(schema)
	aTable, bTable := q+".a_rows", q+".b_rows"
	var aID, bID string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+aTable+`(label) values('a') returning id`).Scan(&aID))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+bTable+`(label, a_id) values('b', $1) returning id`, aID).Scan(&bID))
	if _, err := f.s.DB.Exec(ctx, `update `+aTable+` set b_id = $1 where id = $2`, bID, aID); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{aTable, bTable} {
		if _, err := f.s.DB.Exec(ctx, `update `+tbl+` set deleted_at = now() - interval '31 days'`); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PurgeDeletedRows(ctx); err != nil {
		t.Fatalf("purge: %v", err)
	}
	var na, nb int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+aTable).Scan(&na))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+bTable).Scan(&nb))
	if na != 0 || nb != 0 {
		t.Fatalf("expired two-table cycle should purge, got a=%d b=%d", na, nb)
	}
}

// createAsOwner is the DDL of a table made by app SQL, which belongs to the app's owner role.
func createAsOwner(table, cols, like string) string {
	return `do $$ declare o text := (select relowner::regrole from pg_class where oid = '` + like + `'::regclass);
		begin create table ` + table + `(` + cols + `); execute 'alter table ` + table + ` owner to ' || o; end $$`
}

func expire(t *testing.T, f *fixture, table, id string) {
	t.Helper()
	_, err := f.s.DB.Exec(ctx, `update `+table+` set deleted_at = now() - interval '31 days' where id = $1`, id)
	must(t, err)
}

// a and b reference each other and are expired; a live row references b.
func TestDeletedPurgeClosedCycleKeepsLiveRow(t *testing.T) {
	f := setup(t)
	pr, err := f.publish(t, f.wsA, f.owner, purgeTwoTableCycleApp)
	must(t, err)
	q := quoteTestIdent(appSchema(t, f, pr.App.ID))
	var a, b, live string
	must(t, f.s.DB.QueryRow(ctx, `insert into `+q+`.a_rows(label) values('a') returning id`).Scan(&a))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+q+`.b_rows(label, a_id) values('b', $1) returning id`, a).Scan(&b))
	must(t, f.s.DB.QueryRow(ctx, `insert into `+q+`.a_rows(label, b_id) values('live', $1) returning id`, b).Scan(&live))
	_, err = f.s.DB.Exec(ctx, `update `+q+`.a_rows set b_id = $1 where id = $2`, b, a)
	must(t, err)
	expire(t, f, q+".a_rows", a)
	expire(t, f, q+".b_rows", b)
	must(t, f.s.PurgeDeletedRows(ctx))
	var rows, alive int
	must(t, f.s.DB.QueryRow(ctx, `select count(*), count(*) filter (where deleted_at is null) from (select deleted_at from `+q+`.a_rows union all select deleted_at from `+q+`.b_rows) r`).Scan(&rows, &alive))
	if rows != 3 || alive != 1 {
		t.Fatalf("rows %d, live %d; want 3, 1", rows, alive)
	}
}

// A raw-SQL table without deleted_at can only hold live rows.
func TestDeletedPurgeTreatsTableWithoutArchiveAsLive(t *testing.T) {
	f := setup(t)
	schema, parents, children, grandchildren := publishCascadeChain(t, f, purgeCascadeChainApp)
	kept, keptChild, keptGrand := insertCascadeTriple(t, f, parents, children, grandchildren)
	gone, goneChild, goneGrand := insertCascadeTriple(t, f, parents, children, grandchildren)
	extra := quoteTestIdent(schema) + ".extra"
	_, err := f.s.DB.Exec(ctx, createAsOwner(extra, `g uuid references `+grandchildren+`(id) on delete cascade`, grandchildren))
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into `+extra+` values($1)`, keptGrand)
	must(t, err)
	for _, r := range [][2]string{{parents, kept}, {children, keptChild}, {grandchildren, keptGrand}, {parents, gone}, {children, goneChild}, {grandchildren, goneGrand}} {
		expire(t, f, r[0], r[1])
	}
	counts, err := f.s.CountDeletedRows(ctx)
	must(t, err)
	var del, keep int64
	for _, c := range counts {
		del, keep = del+c.Delete, keep+c.Kept
	}
	if del != 3 || keep != 3 {
		t.Fatalf("count: delete %d, kept %d; want 3, 3", del, keep)
	}
	must(t, f.s.PurgeDeletedRows(ctx))
	for _, tbl := range []string{parents, children, grandchildren, extra} {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+tbl).Scan(&n))
		if n != 1 {
			t.Fatalf("%s: got %d rows, want 1", tbl, n)
		}
	}
}

// Another transaction attaches a live row, or a whole new foreign key, to an
// expired row and commits only after the purge has started.
func TestDeletedPurgeWaitsForConcurrentReference(t *testing.T) {
	f := setup(t)
	schema, parents, children, _ := publishCascadeChain(t, f, purgeCascadeChainApp)
	extra := quoteTestIdent(schema) + ".extra"
	for name, attach := range map[string][]string{
		"row":         {`insert into ` + children + `(parent_id) values('%s')`},
		"foreign key": {createAsOwner(extra, `p uuid references `+parents+`(id) on delete cascade`, parents), `insert into ` + extra + ` values('%s')`},
	} {
		t.Run(name, func(t *testing.T) {
			var parent string
			must(t, f.s.DB.QueryRow(ctx, `insert into `+parents+`(title) values('x') returning id`).Scan(&parent))
			expire(t, f, parents, parent)
			tx, err := f.s.DB.Begin(ctx)
			must(t, err)
			defer tx.Rollback(ctx)
			for _, sql := range attach {
				_, err := tx.Exec(ctx, strings.ReplaceAll(sql, "%s", parent))
				must(t, err)
			}
			done := make(chan error, 1)
			go func() { done <- f.s.PurgeDeletedRows(ctx) }()
			for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
				select {
				case err := <-done:
					t.Fatalf("the purge did not wait: %v", err)
				default:
				}
				must(t, f.s.DB.QueryRow(ctx, `select exists (select 1 from pg_locks l join pg_stat_activity a using (pid) where not l.granted and a.datname = current_database())`).Scan(&waiting))
			}
			must(t, tx.Commit(ctx))
			must(t, <-done)
			var n, archived int
			must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+parents+` where id = $1`, parent).Scan(&n))
			must(t, f.s.DB.QueryRow(ctx, `select count(deleted_at) from `+children).Scan(&archived))
			if n != 1 || archived != 0 {
				t.Fatalf("parent rows %d, archived children %d; want 1, 0", n, archived)
			}
		})
	}
}

// A delete trigger of one table must not lift the time limits for the next one.
func TestDeletedPurgeRestoresTimeLimits(t *testing.T) {
	f := setup(t)
	schema, parents, children, grandchildren := publishCascadeChain(t, f, purgeCascadeChainApp)
	p, c, g := insertCascadeTriple(t, f, parents, children, grandchildren)
	fn := quoteTestIdent(schema) + ".note_limit"
	_, err := f.s.DB.Exec(ctx, `create table public.seen_limits(v text); grant all on public.seen_limits to public;
		create function `+fn+`() returns trigger language plpgsql as $$ begin
			insert into public.seen_limits values(current_setting('statement_timeout') || ' ' || current_setting('lock_timeout'));
			perform set_config('statement_timeout', '0', false), set_config('lock_timeout', '0', false);
			return old; end $$;
		create trigger zz_limit before delete on `+parents+` for each row execute function `+fn+`();
		create trigger zz_limit before delete on `+children+` for each row execute function `+fn+`();
		create trigger zz_limit before delete on `+grandchildren+` for each row execute function `+fn+`()`)
	must(t, err)
	for _, r := range [][2]string{{parents, p}, {children, c}, {grandchildren, g}} {
		expire(t, f, r[0], r[1])
	}
	must(t, f.s.PurgeDeletedRows(ctx))
	var n int
	var limits string
	must(t, f.s.DB.QueryRow(ctx, `select count(*), string_agg(distinct v, ',') from public.seen_limits`).Scan(&n, &limits))
	if n != 3 || limits != "5min 5s" {
		t.Fatalf("%d deletes ran with limits %q, want 3 with 5min 5s", n, limits)
	}
}
