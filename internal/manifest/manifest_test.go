package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustParse(t *testing.T, src string) *Manifest {
	t.Helper()
	m, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return m
}

func TestFixtureManifestsValidate(t *testing.T) {
	files, _ := filepath.Glob("../server/testdata/*/flutics.yaml")
	if len(files) < 2 {
		t.Fatalf("expected fixture manifests, found %d", len(files))
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		m, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		r := Validate(m)
		if !r.OK() {
			t.Fatalf("%s: %s", f, r.Error())
		}
	}
}

const base = `
manifest: 1
name: Test
slug: test-app
tables:
  items:
    columns:
      title: { type: text, required: true }
      status: { type: enum, values: [a, b], default: a }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "true"
      insert: "owner_id = current_user_id()"
`

func expectErr(t *testing.T, src, want string) {
	t.Helper()
	m := mustParse(t, src)
	r := Validate(m)
	if r.OK() {
		t.Fatalf("expected error containing %q, got none", want)
	}
	if !strings.Contains(r.Error(), want) {
		t.Fatalf("expected error containing %q, got %q", want, r.Error())
	}
}

func TestGroupViewsAreWorkspaceScoped(t *testing.T) {
	wsA, wsB := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	setupSQL := func(ws string) string {
		n := Names{Schema: "app_scope", ExportSchema: "exports_app_scope", Role: "app_scope_rt", WorkspaceID: ws}
		p := BuildPlan(nil, mustParse(t, base), n)
		for _, s := range p.Steps {
			if s.Op == "setup" {
				return strings.Join(s.SQL, "\n")
			}
		}
		t.Fatal("no setup step")
		return ""
	}
	a := setupSQL(wsA)
	b := setupSQL(wsB)
	for _, view := range []string{"flutics_groups", "flutics_group_members"} {
		if !strings.Contains(a, `create or replace view "app_scope".`+view+" ") {
			t.Fatalf("%s is not created", view)
		}
	}
	if got := strings.Count(a, "where g.workspace_id = '"+wsA+"'::uuid"); got < 2 {
		t.Fatalf("both group views must be scoped to workspace A, found %d predicates", got)
	}
	if strings.Contains(a, wsB) || !strings.Contains(b, wsB) {
		t.Fatal("group views leak or lose the workspace predicate")
	}
}

func TestRejectsBadSQL(t *testing.T) {
	cases := map[string]string{
		"delete from items":                                  "only SELECT",
		"select 1; select 2":                                 "exactly one statement",
		"select * from flutics.users":                        "schema-qualified",
		"select * from other_table":                          "unknown table",
		"select set_config('flutics.user_id', 'x', true)":    "not allowed",
		"select pg_read_file('/etc/passwd')":                 "not allowed",
		"select * from items for update":                     "FOR UPDATE",
		"with x as (delete from items returning *) select 1": "DELETE",
		"select current_setting('flutics.user_id')":          "not allowed",
		"select nextval('s')":                                "not allowed",
		"select setval('s', 1)":                              "not allowed",
		"select pg_catalog.currval('s')":                     "not allowed",
		"select current_query()":                             "not allowed",
		"select current_database()":                          "not allowed",
		"select current_schema()":                            "not allowed",
		"select current_schema":                              "not allowed",
		"select current_catalog":                             "not allowed",
		"select * from items where title = :missing":         "not declared",
	}
	for sql, want := range cases {
		src := base + "queries:\n  - id: q\n    rate_limit: 10/min\n    sql: \"" + sql + "\"\n"
		expectErr(t, src, want)
	}
}

func TestAcceptsGoodQuery(t *testing.T) {
	src := base + `queries:
  - id: q
    rate_limit: 10/min
    sql: |
      with mine as (select * from items where owner_id = :user_id)
      select m.id, m.title, u.name, 'a:b' as s, now()::date from mine m join flutics_users u on u.id = m.owner_id
      where (:status is null or m.status = :status) limit :limit
    args:
      status: { type: enum, ref: items.status, optional: true }
      limit: { type: int, default: 10, max: 100 }
`
	m := mustParse(t, src)
	r := Validate(m)
	if !r.OK() {
		t.Fatal(r.Error())
	}
	cq := r.Compiled.Queries["q"]
	if len(cq.Params) != 3 || cq.Params[0] != "user_id" {
		t.Fatalf("params: %v", cq.Params)
	}
	if !strings.Contains(cq.SQL, "($1::text)::uuid") || !strings.Contains(cq.SQL, "'a:b'") {
		t.Fatalf("rewrite: %s", cq.SQL)
	}
	if cq.Args["user_id"].Source != "session" {
		t.Fatal("user_id must be session-injected")
	}
}

func TestValidationErrors(t *testing.T) {
	expectErr(t, strings.Replace(base, "slug: test-app", "slug: Bad Slug", 1), "slug")
	expectErr(t, strings.Replace(base, "type: text, required", "type: varchar, required", 1), "unknown type")
	expectErr(t, strings.Replace(base, `insert: "owner_id = current_user_id()"`, `insert: "pg_sleep(1) is null"`, 1), "not allowed")
	expectErr(t, base+"actions:\n  - id: a\n    kind: insert_data\n    table: items\n    args:\n      status: {}\n", "required column \"title\"")
	expectErr(t, base+"actions:\n  - id: a\n    kind: drop_table\n", "must be insert_data")
	expectErr(t, base+`actions:
  - id: tx
    kind: transaction
    args:
      id: { type: uuid }
    assertions:
      - id: bad
        sql: "update items set title = 'x' where id = :id"
        error: { code: BAD, message: "bad" }
    mutations: []
`, "only SELECT")
	expectErr(t, base+"queries:\n  - id: q\n    sql: select 1\n    args:\n      user_id: text\n", "injected from the session")
	expectErr(t, base+"exports:\n  - name: items\n    sql: select id from items\n    columns: {id: uuid}\n", "versioned")
	expectErr(t, base+"exports:\n  - name: items_v1\n    visibility: secret\n    sql: select id from items\n    columns: {id: uuid}\n", "visibility")
	expectErr(t, base+"exports:\n  - name: items_v1\n    visibility: public\n    share_with: [app:x-y]\n    sql: select id from items\n    columns: {id: uuid}\n", "share_with only applies")
	expectErr(t, base+"imports: [test-app.items_v1]\n", "itself")
	expectErr(t, base+"imports: [not valid]\n", "must be <app-slug>")
	expectErr(t, base+`actions:
  - id: tx
    kind: transaction
    args:
      id: { type: uuid }
    mutations:
      - kind: update
        table: items
        into: bad
        where: "id = :id"
        set:
          title: "x"
`, "only insert and sequence.next mutations support into")
	expectErr(t, base+`actions:
  - id: tx
    kind: transaction
    mutations:
      - kind: insert
        table: items
        set:
          title: "x"
`, "is only valid on update")
}

func TestCoerce(t *testing.T) {
	a := &Arg{Name: "n", Type: "int", Max: ptr(10)}
	if _, err := a.Coerce(11.0); err == nil {
		t.Fatal("max not enforced")
	}
	if _, err := a.Coerce(1.5); err == nil {
		t.Fatal("int not enforced")
	}
	if v, err := a.Coerce(3.0); err != nil || *v != "3" {
		t.Fatal(err)
	}
	e := &Arg{Name: "s", Type: "enum", Values: []string{"x"}}
	if _, err := e.Coerce("y"); err == nil {
		t.Fatal("enum not enforced")
	}
	u := &Arg{Name: "u", Type: "uuid"}
	if _, err := u.Coerce("1; drop table x"); err == nil {
		t.Fatal("uuid not enforced")
	}
}

func ptr(f float64) *float64 { return &f }

func TestPlanDestructive(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000000"}
	old := mustParse(t, base)
	Validate(old)
	p := BuildPlan(nil, old, n)
	if p.Destructive {
		t.Fatal("initial plan should not be destructive")
	}
	// additive change
	add := mustParse(t, strings.Replace(base, "      owner_id:", "      note: { type: text }\n      owner_id:", 1))
	Validate(add)
	if p := BuildPlan(old, add, n); p.Destructive {
		t.Fatalf("adding a nullable column is not destructive: %v", p.Summary())
	}
	// drop column
	drop := mustParse(t, strings.Replace(base, "      status: { type: enum, values: [a, b], default: a }\n", "", 1))
	Validate(drop)
	if p := BuildPlan(old, drop, n); !p.Destructive {
		t.Fatal("dropping a column must be destructive")
	}
	// enum narrowing
	narrow := mustParse(t, strings.Replace(base, "values: [a, b]", "values: [a]", 1))
	Validate(narrow)
	if p := BuildPlan(old, narrow, n); !p.Destructive {
		t.Fatal("removing enum values must be destructive")
	}
	// enum widening
	wide := mustParse(t, strings.Replace(base, "values: [a, b]", "values: [a, b, c]", 1))
	Validate(wide)
	if p := BuildPlan(old, wide, n); p.Destructive {
		t.Fatal("adding enum values is not destructive")
	}
	// export contract change
	e1 := mustParse(t, base+"exports:\n  - name: items_v1\n    sql: select id, title from items\n    columns: {id: uuid, title: text}\n")
	e2 := mustParse(t, base+"exports:\n  - name: items_v1\n    sql: select id from items\n    columns: {id: uuid}\n")
	Validate(e1)
	Validate(e2)
	if p := BuildPlan(e1, e2, n); !p.Destructive {
		t.Fatal("changing an export contract must be destructive")
	}
}

func TestPlanBoardRenameCardsDropsChecksBeforeRemap(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	oldBytes, _ := os.ReadFile("testdata/fixture-board-v1.yaml")
	nextBytes, _ := os.ReadFile("testdata/fixture-board-v2.yaml")
	old, _ := Parse(oldBytes)
	next, _ := Parse(nextBytes)
	p := BuildPlan(old, next, n)
	for _, s := range p.Steps {
		if s.Op != "rename_table" || s.Target != "cards -> issues" {
			continue
		}
		sawUpdate := false
		for _, sql := range s.SQL {
			low := strings.ToLower(sql)
			if strings.Contains(low, "drop constraint") && strings.Contains(low, "cards_status_chk") && sawUpdate {
				t.Fatal("status check must be dropped before value-mapping updates")
			}
			if strings.HasPrefix(strings.TrimSpace(low), "update ") {
				sawUpdate = true
			}
		}
	}
}

func TestPlanBoardV1ToV2(t *testing.T) {
	n := Names{Schema: "app_board", ExportSchema: "exports_app_board", Role: "app_board_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	oldBytes, err := os.ReadFile("testdata/fixture-board-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	nextBytes, err := os.ReadFile("testdata/fixture-board-v2.yaml")
	if err != nil {
		t.Fatal(err)
	}
	old, err := Parse(oldBytes)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Parse(nextBytes)
	if err != nil {
		t.Fatal(err)
	}
	if r := Validate(next); !r.OK() {
		t.Fatal(r.Error())
	}
	p := BuildPlan(old, next, n)
	for _, s := range p.Steps {
		if s.Op == "add_column" && s.Target == "issue_activity.issue_id" {
			t.Fatalf("issue_id must come from rename column card_id, not add_column: %v", p.Summary())
		}
	}
	var issuePost, firstStatusCheck int
	for i, s := range p.Steps {
		if s.Op == "migrate_data" && s.Target == "issue_activity" {
			issuePost = i
		}
		if s.Op == "alter_check" && (strings.HasPrefix(s.Target, "issue_activity.from_status") || strings.HasPrefix(s.Target, "issue_activity.to_status")) {
			if firstStatusCheck == 0 {
				firstStatusCheck = i
			}
		}
	}
	if issuePost == 0 {
		t.Fatal("expected issue_activity post_migrate migrate_data step")
	}
	if firstStatusCheck == 0 {
		t.Fatal("expected alter_check on issue_activity status columns")
	}
	if issuePost >= firstStatusCheck {
		t.Fatalf("post_migrate must run before status check constraints (post=%d check=%d)", issuePost, firstStatusCheck)
	}
	for _, s := range p.Steps {
		if s.Op == "alter_check" && strings.HasPrefix(s.Target, "issues.plan") && s.Destructive {
			t.Fatalf("widening issues.plan enum must not be destructive: %v", s)
		}
	}
}

func TestPlanBoardV1StepList(t *testing.T) {
	if os.Getenv("FLUTICS_PLAN_LIST") == "" {
		t.Skip("set FLUTICS_PLAN_LIST=1 to print the v1.1→v2.2 plan")
	}
	n := Names{Schema: "app_board", ExportSchema: "exports_app_board", Role: "app_board_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	oldBytes, err := os.ReadFile("testdata/fixture-board-v1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	nextBytes, err := os.ReadFile("testdata/fixture-board-v2.yaml")
	if err != nil {
		t.Fatal(err)
	}
	old, err := Parse(oldBytes)
	if err != nil {
		t.Fatal(err)
	}
	next, err := Parse(nextBytes)
	if err != nil {
		t.Fatal(err)
	}
	p := BuildPlan(old, next, n)
	skip := map[string]bool{"setup": true, "policies": true, "grants": true, "ensure_export_view": true}
	for _, s := range p.Steps {
		if skip[s.Op] {
			continue
		}
		line := s.Op + " " + s.Target
		if s.Destructive {
			line = "DESTRUCTIVE " + line
		}
		if s.Note != "" {
			line += " (" + s.Note + ")"
		}
		t.Log(line)
	}
	t.Log("destructive:", p.Destructive)
}

func TestPlanBoardRepublishAfterRenameIgnoresRenameFrom(t *testing.T) {
	n := Names{Schema: "app_board", ExportSchema: "exports_app_board", Role: "app_board_rt", WorkspaceID: "00000000-0000-0000-0000-000000000001"}
	nextBytes, err := os.ReadFile("testdata/fixture-board-v2.yaml")
	if err != nil {
		t.Fatal(err)
	}
	old, err := Parse(nextBytes)
	if err != nil {
		t.Fatal(err)
	}
	old.Version = "1.9.9"
	next, err := Parse(nextBytes)
	if err != nil {
		t.Fatal(err)
	}
	p := BuildPlan(old, next, n)
	for _, s := range p.Steps {
		if s.Op == "create_table" || s.Op == "rename_table" {
			t.Fatalf("republish after rename must not create or rename tables, got %s %s in %v", s.Op, s.Target, p.Summary())
		}
		if s.Op == "migrate_data" && (s.Target == "issues" || s.Target == "issue_activity") {
			t.Fatalf("republish must skip post_migrate on renamed tables, got migrate_data %s", s.Target)
		}
	}
}

func TestPlanRenameTable(t *testing.T) {
	n := Names{Schema: "app_x", ExportSchema: "exports_app_x", Role: "app_x_rt", WorkspaceID: "00000000-0000-0000-0000-000000000000"}
	old := mustParse(t, base)
	next := mustParse(t, strings.Replace(base, "  items:\n", "  widgets:\n    rename_from: items\n    post_migrate:\n      - \"update {schema}.widgets set title = coalesce(title, '')\"\n", 1))
	Validate(old)
	Validate(next)
	p := BuildPlan(old, next, n)
	var rename, post, dropItems bool
	for _, s := range p.Steps {
		if s.Op == "rename_table" {
			rename = true
			if len(s.SQL) == 0 || !strings.Contains(s.SQL[0], "rename to") {
				t.Fatalf("rename step SQL: %v", s.SQL)
			}
			if strings.Contains(strings.Join(s.SQL, " "), "drop table") {
				t.Fatal("rename must not drop table")
			}
		}
		if s.Op == "migrate_data" && s.Target == "widgets" {
			post = true
		}
		if s.Op == "drop_table" && s.Target == "items" {
			dropItems = true
		}
	}
	if !rename {
		t.Fatal("expected rename_table step")
	}
	if !post {
		t.Fatal("expected post_migrate migrate_data step")
	}
	if dropItems {
		t.Fatal("renamed table must not be dropped")
	}
}

func TestTableVisibilityExport(t *testing.T) {
	m := mustParse(t, strings.Replace(base, "  items:\n", "  items:\n    visibility: public\n", 1))
	if r := Validate(m); !r.OK() {
		t.Fatal(r.Error())
	}
	e := m.Export("items")
	if e == nil || e.Visibility != Public || e.Kind != "view" {
		t.Fatalf("expected public table export, got %+v", e)
	}
	priv := mustParse(t, base)
	if priv.Export("items") != nil {
		t.Fatal("private tables must not be exported")
	}
}

const snowBase = base + `connections:
  - name: warehouse
    kind: snowflake
`

func TestSnowflakeQuery(t *testing.T) {
	src := snowBase + `queries:
  - id: revenue
    connection: warehouse
    role: FINANCE_ANALYST
    warehouse: REPORTING_WH
    database: ANALYTICS
    schema: FINANCE
    rate_limit: 30/min
    sql: |
      -- semi-structured paths are not placeholders
      select b.region, b.payload:customer.name::string as customer, sum(b.amount) as amount
      from analytics.finance.bookings b
      where b.booked_at >= :since and (:region is null or b.region = :region) and b.owner = :user_email
        and b.note <> 'a:b' and b.tags[0]:x is not null
      group by 1, 2;
    args:
      since: { type: date }
      region: { type: text, optional: true }
`
	m := mustParse(t, src)
	r := Validate(m)
	if !r.OK() {
		t.Fatal(r.Error())
	}
	cq := r.Compiled.Queries["revenue"]
	want := []string{"since", "region", "region", "user_email"}
	if strings.Join(cq.Params, ",") != strings.Join(want, ",") {
		t.Fatalf("params: %v", cq.Params)
	}
	if strings.Count(cq.SQL, "?") != 4 || !strings.Contains(cq.SQL, "payload:customer.name::string") || !strings.Contains(cq.SQL, "'a:b'") || strings.HasSuffix(cq.SQL, ";") {
		t.Fatalf("rewrite: %s", cq.SQL)
	}
	if cq.Query.Role != "FINANCE_ANALYST" || cq.Query.Warehouse != "REPORTING_WH" {
		t.Fatalf("session fields lost: %+v", cq.Query)
	}
	// bare names are shorthand for kind snowflake
	short := mustParse(t, base+"connections: [warehouse]\n")
	if len(short.Connections) != 1 || short.Connections[0].Kind != "snowflake" {
		t.Fatalf("shorthand: %+v", short.Connections)
	}
}

func TestSnowflakeValidation(t *testing.T) {
	q := func(extra, sql string) string {
		return snowBase + "queries:\n  - id: q\n    rate_limit: 10/min\n" + extra + "    sql: \"" + sql + "\"\n"
	}
	cases := map[string]string{
		q("    connection: other\n", "select 1"):                                                                                           `connection "other" is not declared`,
		q("    role: ANALYST\n", "select 1 from items"):                                                                                    "role: only valid on queries with a Snowflake connection",
		q("    warehouse: WH\n", "select 1 from items"):                                                                                    "warehouse: only valid",
		q("    database: DB\n    schema: S\n", "select 1 from items"):                                                                      "database: only valid",
		q("    connection: warehouse\n    role: \\\"x y\\\"\n", "select 1"):                                                                "unquoted Snowflake identifier",
		q("    connection: warehouse\n", "delete from t"):                                                                                  "only SELECT or WITH",
		q("    connection: warehouse\n", "select 1; drop table t"):                                                                         "exactly one statement",
		q("    connection: warehouse\n", "with x as (select 1) insert into t select * from x"):                                             "INSERT is not allowed",
		q("    connection: warehouse\n", "select system$cancel_all_queries(1)"):                                                            "not allowed",
		q("    connection: warehouse\n", "select * from identifier(:t)"):                                                                   "IDENTIFIER is not allowed",
		q("    connection: warehouse\n", "select * from t where a = :missing"):                                                             "not declared in args",
		base + "connections:\n  - name: pg\n    kind: postgres\n":                                                                          "must be snowflake",
		base + "connections:\n  - name: Bad Name\n":                                                                                        "lowercase identifiers",
		snowBase + "actions:\n  - id: a\n    kind: insert_data\n    connection: warehouse\n    table: items\n    args:\n      title: {}\n": "snowflake connections are read-only",
		base + "actions:\n  - id: a\n    kind: insert_data\n    connection: nope\n    table: items\n    args:\n      title: {}\n":          `connection "nope" is not declared`,
	}
	for src, want := range cases {
		expectErr(t, src, want)
	}
	// quoted identifiers and string literals may contain denied words
	ok := mustParse(t, q("    connection: warehouse\n", `select \"update\", 'delete me' as s from t`))
	if r := Validate(ok); !r.OK() {
		t.Fatal(r.Error())
	}
}
