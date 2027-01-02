package core

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

// A function that runs SQL given as text, written as a field, could set the
// user of the session and read another user's rows.
func TestFieldFunctionsCannotPassRowRules(t *testing.T) {
	f := setup(t)
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	const notes = `manifest: 1
name: Notes
slug: notes-sec
tables:
  notes:
    columns: { body: { type: text } }
    rls: { select: "created_by = current_user_id()", insert: "true" }
actions:
  - { id: add, kind: insert_data, table: notes, args: { body: {} }, rate_limit: 100/min }
queries:
  - { id: list, sql: "select body as word from notes", rate_limit: 100/min }
exports:
  - { name: words_v1, kind: view, sql: "select body as word from notes", columns: { word: text } }
`
	const reader = `manifest: 1
name: Reader
slug: reader-sec
imports: [notes-sec.words_v1]
queries:
  - { id: list, sql: "select word from words_v1", rate_limit: 100/min }
`
	app, err := f.publish(t, f.wsA, f.owner, notes)
	must(t, err)
	importer, err := f.publish(t, f.wsA, f.owner, reader)
	must(t, err)
	for _, u := range []struct {
		id   *Identity
		body string
	}{{alice, "alicenote"}, {bob, "bobsecret"}} {
		_, err = f.s.RunAction(ctx, app.App.ID, "add", map[string]any{"body": u.body}, u.id, nil)
		must(t, err)
	}

	inner := "select to_tsvector('simple', n.body) from (select set_config('flutics.user_id', " +
		manifest.QuoteLiteral(bob.UserID) + ", true) offset 0) s, lateral (select body from notes where s is not null) n"
	attack := "select ((" + manifest.QuoteLiteral(inner) + "::text).ts_stat).word as word"
	rt, err := f.s.runtimeFor(ctx, app.App.ID)
	must(t, err)
	words := func(sql string) string {
		t.Helper()
		tx, err := f.s.beginSession(ctx, rt, alice, true, 0)
		must(t, err)
		defer tx.Rollback(ctx)
		var out string
		must(t, tx.QueryRow(ctx, "select coalesce(string_agg(word, ' '), '') from ("+sql+") q").Scan(&out))
		return out
	}
	if got := words("select body as word from notes"); got != "alicenote" {
		t.Fatalf("the row rules should show Alice only her note, got %q", got)
	}
	if got := words(attack); !strings.Contains(got, "bobsecret") {
		t.Fatalf("the technique does not work on this Postgres, so this test proves nothing: %q", got)
	}

	bad := func(src string) string {
		return strings.ReplaceAll(src, `"select body as word from notes"`, `"`+attack+`"`)
	}
	if _, err := f.publish(t, f.wsA, f.owner, bad(notes)); err == nil || !strings.Contains(err.Error(), "ts_stat() is not allowed") {
		t.Fatalf("publish: %v", err)
	}

	// Published by a server that did not check fields yet.
	m, err := manifest.Parse([]byte(bad(notes)))
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.app_versions set manifest = $2 where id = $1`, rt.VersionID, m)
	must(t, err)
	f.s.rtCache.Clear()
	for name, id := range map[string]string{"app notes-sec": app.App.ID, "imported app notes-sec": importer.App.ID} {
		_, err := f.s.RunQuery(ctx, id, "list", nil, alice)
		if status(err) != 409 || !strings.HasPrefix(err.Error(), name+" must be corrected and published again") {
			t.Errorf("%s: %v", name, err)
		}
	}

	_, err = f.publish(t, f.wsA, f.owner, strings.Replace(notes, "name: Notes", "name: Notes fixed", 1))
	must(t, err)
	for _, id := range []string{app.App.ID, importer.App.ID} {
		if _, err := f.s.RunQuery(ctx, id, "list", nil, alice); err != nil {
			t.Errorf("after a corrected publish: %v", err)
		}
	}
}

// A function that a new Postgres version adds must be classified in
// internal/manifest/sqlfuncs.go, or fields with its name are taken for columns.
func TestOneArgumentFunctionsAreClassified(t *testing.T) {
	f := setup(t)
	rows, err := f.s.DB.Query(ctx, `select distinct proname from pg_proc
		where pronamespace in ('pg_catalog'::regnamespace, 'flutics_rt'::regnamespace) and prokind in ('f', 'a', 'w')
			and pronargs >= 1 and pronargs - pronargdefaults <= 1 and proargtypes[0] not in ('internal'::regtype, 'cstring'::regtype)`)
	must(t, err)
	defer rows.Close()
	n := 0
	for ; rows.Next(); n++ {
		var name string
		must(t, rows.Scan(&name))
		if !manifest.KnownFunc(name) {
			t.Errorf("%s() is not classified", name)
		}
	}
	must(t, rows.Err())
	if n < 500 {
		t.Fatalf("only %d functions found", n)
	}
}
