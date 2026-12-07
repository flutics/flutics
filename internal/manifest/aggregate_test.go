package manifest

import (
	"strings"
	"testing"
)

const aggBase = `manifest: 1
name: Test
slug: test-app
tables:
  orders:
    columns:
      status: { type: enum, values: [open, paid] }
      total: { type: number }
      note: { type: text }
      placed: { type: timestamp }
    rls: { select: "true" }
`

func aggValidate(t *testing.T, query string) *Result {
	t.Helper()
	return Validate(mustParse(t, aggBase+"queries:\n  - id: r\n    rate_limit: 10/min\n"+query))
}

func TestAggregateCompiles(t *testing.T) {
	m := mustParse(t, aggBase+`queries:
  - id: r
    rate_limit: 10/min
    args:
      status: { type: text, optional: true }
    aggregate:
      table: orders
      group_by: [status]
      bucket: { column: placed, by: month, as: month }
      metrics:
        - { fn: sum, column: total, as: revenue }
        - { fn: count, as: n }
      filters:
        - { column: status, op: eq, arg: status }
`)
	res := Validate(m)
	if !res.OK() {
		t.Fatal(res.Error())
	}
	sql := m.Queries[0].SQL
	for _, want := range []string{`date_trunc('month', "placed") as "month"`, `sum("total") as "revenue"`, `count(*) as "n"`, `group by "status", date_trunc('month', "placed")`, "limit 1000", `"status" = :status`} {
		if !strings.Contains(sql, want) {
			t.Errorf("sql missing %q: %s", want, sql)
		}
	}
	if res := Validate(m); !res.OK() { // republishing a stored manifest recompiles
		t.Fatal(res.Error())
	}
}

func TestAggregateRejectsBadDeclarations(t *testing.T) {
	cases := map[string]string{
		"unknown table":     "    aggregate: { table: nope, metrics: [{ fn: count, as: n }] }\n",
		"unknown column":    "    aggregate: { table: orders, group_by: [nope], metrics: [{ fn: count, as: n }] }\n",
		"sum on text":       "    aggregate: { table: orders, metrics: [{ fn: sum, column: note, as: s }] }\n",
		"bad fn":            "    aggregate: { table: orders, metrics: [{ fn: median, column: total, as: s }] }\n",
		"bad bucket":        "    aggregate: { table: orders, bucket: { column: placed, by: year }, metrics: [{ fn: count, as: n }] }\n",
		"bucket non-date":   "    aggregate: { table: orders, bucket: { column: total, by: day }, metrics: [{ fn: count, as: n }] }\n",
		"no metrics":        "    aggregate: { table: orders, group_by: [status] }\n",
		"duplicate name":    "    aggregate: { table: orders, group_by: [status], metrics: [{ fn: count, as: status }] }\n",
		"bad alias":         "    aggregate: { table: orders, metrics: [{ fn: count, as: 'n; drop' }] }\n",
		"undeclared arg":    "    aggregate: { table: orders, metrics: [{ fn: count, as: n }], filters: [{ column: status, op: eq, arg: s }] }\n",
		"arg type mismatch": "    args: { s: { type: int, optional: true } }\n    aggregate: { table: orders, metrics: [{ fn: count, as: n }], filters: [{ column: status, op: eq, arg: s }] }\n",
		"bad op":            "    aggregate: { table: orders, metrics: [{ fn: count, as: n }], filters: [{ column: status, op: like, arg: s }] }\n",
		"limit too big":     "    aggregate: { table: orders, limit: 10001, metrics: [{ fn: count, as: n }] }\n",
	}
	for name, q := range cases {
		if res := aggValidate(t, q); res.OK() {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := Parse([]byte(aggBase + "queries:\n  - id: r\n    sql: select 1\n    aggregate: { table: orders, metrics: [{ fn: count, as: n }] }\n")); err == nil {
		t.Error("aggregate with sql should fail to parse")
	}
	if _, err := Parse([]byte(aggBase + "queries:\n  - id: r\n    aggregate: { tabel: orders }\n")); err == nil {
		t.Error("unknown aggregate key should fail to parse")
	}
}
