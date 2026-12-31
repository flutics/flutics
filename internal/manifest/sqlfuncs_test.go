package manifest

import (
	"strings"
	"testing"
)

func TestSQLFunctionsAreRefusedUnlessListed(t *testing.T) {
	src := func(hook, sql string) *Manifest {
		m, err := Parse([]byte(`manifest: 1
name: Fn
slug: fn-app
tables:
  items:
    columns: { title: { type: text } }
` + hook + `queries:
  - id: q
    sql: ` + sql + `
    rate_limit: 10/min
`))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	hook := `    hooks:
      - create or replace function {schema}.my_total(x int) returns int language sql as $$ select x $$
`
	for _, ok := range []struct{ hook, sql string }{
		{"", "select coalesce(lower(title), '') as t, count(*) as n, extract(year from now()) as y from items group by 1"},
		{"", "select id from items where flutics_rt.has_group('ops') and pg_catalog.length(title) > 1"},
		{"", "select id from items where jsonb(title) is not null"},
		{hook, "select my_total(1) as n from items"},
	} {
		if r := Validate(src(ok.hook, ok.sql)); !r.OK() {
			t.Errorf("%s: %s", ok.sql, r.Error())
		}
	}
	for _, sql := range []string{"select my_total(1) as n from items", "select soundex(title) as n from items", "select pg_catalog.soundex(title) as n from items"} {
		m := src("", sql)
		if r := Validate(m); r.OK() || !strings.Contains(r.Error(), "is not known") {
			t.Errorf("%s was accepted: %v", sql, r.Errors)
		}
		if r := ValidateStored(m); !r.OK() { // an installed app keeps running
			t.Errorf("stored %s: %s", sql, r.Error())
		}
	}
	if r := Validate(src(hook, `select 1 as n from "my_total()"`)); r.OK() {
		t.Error("a function name was accepted as a table")
	}
	if r := ValidateStored(src("", "select pg_sleep(1) as n from items")); r.OK() {
		t.Error("the deny list must also hold for installed apps")
	}
}
