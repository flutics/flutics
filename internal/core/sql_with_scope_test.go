package core

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

// A WITH name hides a system catalog only inside its scope. The plan Postgres
// makes shows which of the two a query reads, and the check must agree.
func TestWithNamesFollowPostgresScope(t *testing.T) {
	f := setup(t)
	const one = "select 'x'::text as relname offset 0"
	for _, c := range []struct {
		sql     string
		catalog bool // Postgres reads the real pg_class
	}{
		// own body
		{"with pg_class as (select relname from pg_class) select relname from pg_class", true},
		{"with recursive pg_class as (" + one + ") select relname from pg_class", false},
		{"with recursive pg_class(n) as (select 1 union all select n + 1 from pg_class where n < 3) select n from pg_class", false},
		// queries of the same list
		{"with a as (select relname from pg_class), pg_class as (" + one + ") select a.relname from a, pg_class", true},
		{"with recursive a as (select relname from pg_class), pg_class as (" + one + ") select relname from a", false},
		{"with pg_class as (" + one + "), a as (select relname from pg_class) select relname from a", false},
		{"with a as (with pg_class as (" + one + ") select relname from pg_class), b as (select relname from pg_class) select a.relname from a, b", true},
		// nested queries see outer names, outer queries do not see nested ones
		{"select relname from pg_class where relname in (with pg_class as (" + one + ") select relname from pg_class)", true},
		{"select c.relname from (with pg_class as (" + one + ") select relname from pg_class) s, pg_class c", true},
		{"with pg_class as (" + one + ") select (select relname from pg_class limit 1) from (select 1) s", false},
		{"with pg_class as (" + one + ") select relname from (with b as (select relname from pg_class) select relname from b) s", false},
		{"with pg_class as (" + one + ") select relname from (with pg_class as (select relname from pg_class) select relname from pg_class) s", false},
		{"with b as (with pg_class as (select relname from pg_class) select relname from pg_class) select relname from b", true},
		// UNION arms
		{"(with pg_class as (" + one + ") select relname::text from pg_class) union all select relname::text from pg_class", true},
		{"select relname::text from pg_class union all (with pg_class as (" + one + ") select relname from pg_class)", true},
		{"with pg_class as (" + one + ") select relname from pg_class union all select relname from pg_class", false},
		{"with pg_class as (" + one + ") (select relname from pg_class except select 'y') limit (select count(*) from pg_class)", false},
		// LATERAL
		{"select l.relname from (select 1) s, lateral (with pg_class as (" + one + ") select relname from pg_class) l, lateral (select relname from pg_class) m", true},
		{"with pg_class as (" + one + ") select l.relname from (select 1) s, lateral (select relname from pg_class) l", false},
		// quoted names keep their case
		{`with "PG_CLASS" as (` + one + `) select relname from PG_CLASS`, true},
		{`with "PG_CLASS" as (` + one + `) select relname from "PG_CLASS"`, false},
	} {
		rows, err := f.s.DB.Query(ctx, "explain (costs off) "+c.sql)
		must(t, err)
		var plan strings.Builder
		for rows.Next() {
			var line string
			must(t, rows.Scan(&line))
			plan.WriteString(line + "\n")
		}
		must(t, rows.Err())
		// These two scans read the WITH query.
		tables := strings.NewReplacer("CTE Scan on pg_class", "", "WorkTable Scan on pg_class", "").Replace(plan.String())
		real := strings.Contains(tables, " on pg_class") || strings.Contains(tables, "using pg_class_")
		if real != c.catalog {
			t.Errorf("%s: Postgres reads the catalog = %v, expected %v\n%s", c.sql, real, c.catalog, plan.String())
		}
		err = manifest.CheckSelect(c.sql, map[string]bool{})
		if refused := err != nil && strings.Contains(err.Error(), `unknown table "pg_class"`); refused != c.catalog || err != nil && !refused {
			t.Errorf("%s: check says %v, Postgres reads the catalog = %v", c.sql, err, c.catalog)
		}
	}
}
