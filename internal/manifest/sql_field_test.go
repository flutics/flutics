package manifest

import (
	"strings"
	"testing"
)

const fieldApp = `manifest: 1
name: Fields
slug: fields
imports: [other.view_v1]
tables:
  items:
    columns:
      title: { type: text }
      version: { type: text }
      xml: { type: text }
      ts_stat: { type: text }
      oid: { type: text }
  notes:
    columns: { title: { type: text } }
    rls: { select: "RLS" }
queries:
  - id: q
    sql: |
      QUERY
    rate_limit: 10/min
`

func checkFieldSQL(t *testing.T, sql string, stored bool) error {
	t.Helper()
	m, err := Parse([]byte(strings.NewReplacer("QUERY", sql, "RLS", "true").Replace(fieldApp)))
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	r := validate(m, stored)
	for _, e := range r.Errors {
		if e.Path != "queries.q.sql" {
			t.Fatalf("%s: unexpected %v", sql, e)
		}
		return errString(e.Message)
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

func TestFunctionsWrittenAsFields(t *testing.T) {
	for _, sql := range []string{
		"select (1).pg_backend_pid from notes",
		"select n.pg_backend_pid from notes n",
		"select notes.ts_stat from notes",
		"select N.TS_STAT from notes n",
		`select "n"."ts_stat" from notes n`,
		"select (n.title).ts_stat from notes n",
		"select (n).ts_stat from notes n",
		"select (n.*).ts_stat from notes n",
		"select ('select 1'::text).ts_stat from notes",
		"select ((array['select 1'])[1]).ts_stat from notes",
		"select ((jsonb_each_text('{}')).value).ts_stat.word from notes",
		"select ((title).ts_stat).word from notes",
		"select (ts_stat).ts_stat from items",
		"select fields.notes.ts_stat from notes",
		"select n.made_up from notes n",
		"select (1).made_up from notes",
		"select n.to_regclass from notes n",
		"select i.to_regclass from view_v1 i",
		"select i.ts_stat from view_v1 i",
		"select (i.title).xmlcomment from view_v1 i",
		"select nobody.xml from items",
		"select title from notes n where n.ts_stat is null",
		"select title from notes n order by n.ts_stat",
		"select count(*) from notes n group by n.ts_stat",
		"select count(*) from notes n having max(n.ts_stat) is null",
		"select count(*) filter (where n.ts_stat is null) from notes n",
		"select 1 from notes a join notes b on a.ts_stat = b.title",
		"select (select n.ts_stat) from notes n",
		// the alias means something else in a nested query
		"select n.ts_stat, (select n.ts_stat from notes n limit 1) from items n",
		"select n.ts_stat, (select count(*) from notes n tablesample bernoulli(50) where n.ts_stat is null) from items n",
		"select n.ts_stat from items n where exists (select from notes n where n.ts_stat is null union select)",
		"select notes.ts_stat from items notes union select notes.ts_stat from notes",
		`select "coalesce".ts_stat from items "coalesce", lateral (select "coalesce".ts_stat from coalesce('select 1'::text)) x`,
		"select lower.ts_stat from items lower, lateral (select lower.ts_stat from lower('select 1')) x",
		"select n.oid, (select count(*) from notes n where n.oid is null) from items n",
		// the column is there, but under another name
		"select s.ts_stat from (select ts_stat as a from items) s",
		"select s.ts_stat from (select ts_stat from items) s(a)",
		`select s.ts_stat from (select title as "TS_STAT" from items) s`,
		"select s.ts_stat from (select * from items) s(id)",
		"select s.ts_stat from (select * from (select ts_stat from items) x(a)) s",
		"select s.ts_stat from (select ts_stat.* from notes ts_stat) s",
		"select s.ts_stat from (select title from notes union select ts_stat from items) s",
		"select s.ts_stat from (values ('select 1')) s",
		"select j.ts_stat from (items a join notes b on true) as j(a)",
		"select j.ts_stat from items a join items b using (id) as j",
		"select j.oid from items a join items b using (id) as j",
		"with c as (select title from notes) select c.ts_stat from c",
		"with c(a) as (select ts_stat from items) select c.ts_stat from c",
		"with items as (select title from notes) select items.ts_stat from items",
		"with c as (select ts_stat from items) select c.ts_stat, (with c as (select title from notes) select c.ts_stat from c) from c",
		"with recursive c as (select * from c) select c.ts_stat from c",
		`select 1 from "items.title"`,
		`select 1 from "items.*"`,
	} {
		if err := checkFieldSQL(t, sql, false); err == nil {
			t.Errorf("accepted: %s", sql)
		}
	}
	for _, sql := range []string{
		"select i.version, i.xml, i.ts_stat, i.oid, i.id, i.ctid from items i",
		"select items.ts_stat from items",
		"select ts_stat, title from items",
		"select i.* from items i",
		"select i.version, i.name, i.total, i.key from view_v1 i",
		"select u.name, u.email from flutics_users u",
		"select n.lower from notes n",
		"select (jsonb_each('{}')).key, (jsonb_each('{}')).value from notes",
		"select (x).f1 from (select row(1, 2) as x) s",
		"select (x).mine from (select n as x, n.title as mine from notes n) s",
		"select (array_agg(n.title))[1] from notes n",
		"select e.value from notes n, jsonb_each(to_jsonb(n)) e",
		"select r.xml from jsonb_to_record('{}') as r(xml text)",
		"select r.xml from unnest(array['a']) as r(xml)",
		"select s.ts_stat from (select * from items) s",
		"select s.ts_stat from (select i.* from items i join notes n on n.id = i.id) s",
		"select s.ts_stat from (select i.ts_stat from items i) s",
		"select s.ts_stat from (select title as ts_stat from notes) s",
		"select s.ts_stat from (select title from notes) s(ts_stat)",
		"select s.ts_stat from (select ts_stat from items union all select title from notes) s",
		"select j.ts_stat from (items a join notes b on true) as j",
		"select n.version, (select count(*) from notes n where n.title is null) from items n",
		"select j.ts_stat, j.id, a.oid from items a join items b using (id, ts_stat) as j",
		"select i.ts_stat from items i tablesample system (50)",
		"with c as (select * from items) select c.ts_stat from c",
		"with c(ts_stat) as (select title from notes) select c.ts_stat from c",
		"with a as (select * from items), b as (select * from a) select b.ts_stat from b",
		"with recursive r(oid) as (select 1 union all select r.oid + 1 from r where r.oid < 3) select r.oid from r",
	} {
		if err := checkFieldSQL(t, sql, false); err != nil {
			t.Errorf("refused: %s: %v", sql, err)
		}
	}
}

func TestStoredManifestFieldRules(t *testing.T) {
	// The same as for a call: the deny list holds, unlisted functions keep running.
	for _, sql := range []string{"select n.ts_stat from notes n", "select (title).ts_stat from notes", "select (1).pg_backend_pid from notes"} {
		if checkFieldSQL(t, sql, true) == nil {
			t.Errorf("stored: accepted %s", sql)
		}
	}
	for _, sql := range []string{"select n.made_up from notes n", "select i.version, i.oid from view_v1 i", "select i.ts_stat from items i"} {
		if err := checkFieldSQL(t, sql, true); err != nil {
			t.Errorf("stored: refused %s: %v", sql, err)
		}
	}
}

func TestHooksThatAlterTablesMayAddColumns(t *testing.T) {
	src := strings.NewReplacer("QUERY", "select n.search from notes n", "RLS", "true").Replace(fieldApp)
	hook := "  notes:\n    hooks: [\"alter table {schema}.notes add column search tsvector\"]\n"
	for _, c := range []struct {
		src string
		ok  bool
	}{{src, false}, {strings.Replace(src, "  notes:\n", hook, 1), true}} {
		m, err := Parse([]byte(c.src))
		if err != nil {
			t.Fatal(err)
		}
		if r := Validate(m); r.OK() != c.ok {
			t.Errorf("ok=%v, want %v: %s", r.OK(), c.ok, r.Error())
		}
	}
}

// Every place of a manifest that holds SQL must refuse it, at its own path.
func TestFieldFunctionsAreRefusedEverywhere(t *testing.T) {
	const app = `manifest: 1
name: P
slug: p-app
tables:
  items:
    columns: { title: { type: text } }
    rls: { select: "RLS" }
queries:
  - { id: q, sql: "QUERY", rate_limit: 1/min }
exports:
  - { name: exp_v1, kind: view, sql: "EXPORT", columns: { title: text } }
realtime:
  - { name: ch, authorize: "AUTHORIZE" }
actions:
  - id: tx
    kind: transaction
    args: { title: {} }
    assertions:
      - { id: a1, sql: "ASSERT", error: { code: E, message: e } }
    mutations:
      - { kind: update, table: items, where: "WHERE", set: { title: ":title" } }
    publishes:
      - { channel: ch, sql: "PUBLISH" }
    caches:
      - { namespace: ns, sql: "CACHE" }
    emits:
      - { type: p-app.e.v1, sql: "EMIT" }
`
	places := []string{"RLS", "QUERY", "EXPORT", "AUTHORIZE", "ASSERT", "WHERE", "PUBLISH", "CACHE", "EMIT"}
	for _, place := range places {
		var subst []string
		for _, p := range places {
			bad := p == place
			switch {
			case p == "RLS" || p == "WHERE":
				subst = append(subst, p, map[bool]string{true: "items.ts_stat is null", false: "items.title is null"}[bad])
			default:
				subst = append(subst, p, map[bool]string{true: "select items.ts_stat as title from items", false: "select items.title from items"}[bad])
			}
		}
		m, err := Parse([]byte(strings.NewReplacer(subst...).Replace(app)))
		if err != nil {
			t.Fatal(err)
		}
		for name, check := range map[string]func(*Manifest) *Result{"publish": Validate, "stored": ValidateStored} {
			if r := check(m); !strings.Contains(r.Error(), "ts_stat() is not allowed") {
				t.Errorf("%s at %s: %q", place, name, r.Error())
			}
		}
	}
}

// The same forms are compared with Postgres in TestWithNamesFollowPostgresScope.
func TestWithNamesAreScoped(t *testing.T) {
	for _, sql := range []string{
		"with pg_class as (select relname from pg_class) select relname from pg_class",
		"with a as (select relname from pg_class), pg_class as (select 1) select relname from a",
		"select relname from pg_class where exists (with pg_class as (select 1) select 1 from pg_class)",
		"(with pg_class as (select 1) select 1 from pg_class) union select 1 from pg_class",
		"select 1 from notes n, lateral (with pg_class as (select 1) select 1 from pg_class) l, lateral (select 1 from pg_class) m",
	} {
		for _, stored := range []bool{false, true} {
			if err := checkFieldSQL(t, sql, stored); err == nil || !strings.Contains(err.Error(), `unknown table "pg_class"`) {
				t.Errorf("stored=%v %s: %v", stored, sql, err)
			}
		}
	}
	for _, sql := range []string{
		"with a as (select title from notes), b as (select title from a) select b.title from b",
		"with notes as (select title from notes) select n.title from notes n",
		"with recursive r(n) as (select 1 union all select n + 1 from r where n < 3) select r.n from r",
		"with recursive a as (select title from b), b as (select title from notes) select a.title from a",
		"with a as (select title from notes) select x.title from (with b as (select title from a) select title from b) x union all select title from a",
	} {
		if err := checkFieldSQL(t, sql, false); err != nil {
			t.Errorf("%s: %v", sql, err)
		}
	}
}
