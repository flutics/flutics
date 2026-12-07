package manifest

import (
	"strings"
	"testing"
)

const semBase = `manifest: 1
name: Metrics
slug: metrics-app
imports: [sales.line_facts_v1]
tables:
  cost_entries:
    columns:
      period: { type: date, required: true }
      kind: { type: text, required: true }
      product_code: { type: text }
      state: { type: text }
      amount_minor: { type: bigint, required: true }
    rls: { select: "has_group('finance')" }
semantic:
  models:
    - name: sales_lines
      table: line_facts_v1
      columns: { product_code: text, state: text, ordered_on: date, gross_revenue_minor: bigint, qty: int, tax_minor: bigint }
      dimensions:
        - { name: product_code, type: categorical }
        - { name: state, type: categorical }
        - { name: ordered_on, type: time, grain: day }
      measures:
        - { name: revenue_minor, agg: sum, column: gross_revenue_minor }
        - { name: units, agg: sum, column: qty }
        - { name: tax_minor, agg: sum, column: tax_minor }
      time: ordered_on
    - name: costs
      table: cost_entries
      dimensions:
        - { name: product_code, type: categorical }
        - { name: state, type: categorical }
        - { name: kind, type: categorical }
        - { name: period, type: time, grain: month }
      measures:
        - { name: cost_minor, agg: sum, column: amount_minor }
      time: period
  metrics:
    - { name: revenue, type: simple, measure: revenue_minor, status: certified }
    - { name: units, type: simple, measure: units }
    - { name: tax, type: simple, measure: tax_minor }
    - { name: materials, type: simple, measure: cost_minor, where: { kind: materials }, requires: [finance] }
    - { name: delivery, type: simple, measure: cost_minor, where: { kind: delivery }, requires: [finance] }
    - { name: avg_price, type: ratio, numerator: revenue, denominator: units }
    - { name: profit, type: derived, expr: "revenue - tax - (materials + delivery)", requires: [finance] }
`

func semManifest(t *testing.T, edit func(string) string) (*Manifest, *Result) {
	t.Helper()
	m := mustParse(t, edit(semBase))
	return m, Validate(m)
}

func TestSemanticValidatesAndStrictKeys(t *testing.T) {
	if _, res := semManifest(t, func(s string) string { return s }); !res.OK() {
		t.Fatal(res.Error())
	}
	bad := map[string]func(string) string{
		"typo key": func(s string) string {
			return strings.Replace(s, "requires: [finance] }\n    - { name: delivery", "requirez: [finance] }\n    - { name: delivery", 1)
		},
		"unknown measure": func(s string) string { return strings.Replace(s, "measure: units }", "measure: nope }", 1) },
		"unknown column":  func(s string) string { return strings.Replace(s, "column: qty }", "column: nope }", 1) },
		"sum of text":     func(s string) string { return strings.Replace(s, "column: amount_minor }", "column: kind }", 1) },
		"cycle": func(s string) string {
			return strings.Replace(s, `expr: "revenue - tax - (materials + delivery)"`, `expr: "profit + 1"`, 1)
		},
		"bad expr":        func(s string) string { return strings.Replace(s, "revenue - tax", "revenue ** tax", 1) },
		"unknown in expr": func(s string) string { return strings.Replace(s, "revenue - tax", "revenue - taxes", 1) },
		"where on time": func(s string) string {
			return strings.Replace(s, "where: { kind: materials }", "where: { period: x }", 1)
		},
		"derived without metrics": func(s string) string {
			return strings.Replace(s, `expr: "revenue - tax - (materials + delivery)"`, `expr: "1 + 2"`, 1)
		},
		"metric named time": func(s string) string { return strings.Replace(s, "name: units,", "name: time,", 1) },
		"bad status":        func(s string) string { return strings.Replace(s, "status: certified", "status: final", 1) },
		"import without columns": func(s string) string {
			return strings.Replace(s, "      columns: { product_code: text, state: text, ordered_on: date, gross_revenue_minor: bigint, qty: int, tax_minor: bigint }\n", "", 1)
		},
	}
	for name, edit := range bad {
		t.Run(name, func(t *testing.T) {
			m, err := Parse([]byte(edit(semBase)))
			if err != nil {
				return // unknown keys are rejected at parse
			}
			if res := Validate(m); res.OK() {
				t.Fatal("expected a validation error")
			}
		})
	}
}

func TestCompileMetricsJoinsAggregatesAndGuardsDivision(t *testing.T) {
	m, res := semManifest(t, func(s string) string { return s })
	if !res.OK() {
		t.Fatal(res.Error())
	}
	plan, err := CompileMetrics(m, MetricRequest{Metrics: []string{"profit", "avg_price"}, GroupBy: []string{"product_code", "state"},
		Time: &MetricTime{From: "2026-11-15", To: "2026-12-10", Grain: "month"}}, []string{"finance"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"full outer join", `using ("product_code", "state", "time")`, "nullif((", `coalesce(g`, "limit 1001", `date_trunc('month', "ordered_on") as "time"`, `date_trunc('month', "period") as "time"`} {
		if !strings.Contains(plan.SQL, want) {
			t.Errorf("sql missing %q:\n%s", want, plan.SQL)
		}
	}
	if strings.Contains(plan.SQL, "materials") || strings.Contains(plan.SQL, "'delivery'") {
		t.Errorf("a metric where value must be bound, not pasted:\n%s", plan.SQL)
	}
	// range snaps outward: 2026-11-15 -> 2026-11-01, 2026-12-10 -> 2027-01-01
	rng := plan.Lineage["range"].(map[string]any)
	if rng["from"] != "2026-11-01" || rng["to"] != "2027-01-01" {
		t.Errorf("range = %v", rng)
	}
	got := map[string]bool{}
	for _, p := range plan.Params {
		got[p.(string)] = true
	}
	for _, v := range []string{"materials", "delivery", "2026-11-01", "2027-01-01"} {
		if !got[v] {
			t.Errorf("param %q not bound: %v", v, plan.Params)
		}
	}
	if strings.Join(plan.Columns, ",") != "product_code,state,time,profit,avg_price" {
		t.Errorf("columns = %v", plan.Columns)
	}
}

func TestCompileMetricsFailsClosedAndRejectsBadInput(t *testing.T) {
	m, _ := semManifest(t, func(s string) string { return s })
	cases := map[string]struct {
		req    MetricRequest
		groups []string
		want   string
	}{
		"missing group":    {MetricRequest{Metrics: []string{"profit"}}, []string{"sales"}, `needs group "finance"`},
		"via component":    {MetricRequest{Metrics: []string{"profit"}}, nil, "finance"},
		"unknown metric":   {MetricRequest{Metrics: []string{"nope"}}, nil, "unknown metric"},
		"dim not in model": {MetricRequest{Metrics: []string{"revenue", "materials"}, GroupBy: []string{"nope"}}, []string{"finance"}, `dimension "nope"`},
		"bad grain":        {MetricRequest{Metrics: []string{"revenue"}, Time: &MetricTime{Grain: "year"}}, nil, "grain"},
		"bad date":         {MetricRequest{Metrics: []string{"revenue"}, Time: &MetricTime{From: "yesterday"}}, nil, "YYYY-MM-DD"},
		"time as dim":      {MetricRequest{Metrics: []string{"revenue"}, GroupBy: []string{"ordered_on"}}, nil, "categorical"},
		"huge limit":       {MetricRequest{Metrics: []string{"revenue"}, Limit: 99999}, nil, "limit"},
		"dup metric":       {MetricRequest{Metrics: []string{"revenue", "revenue"}}, nil, "twice"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CompileMetrics(m, c.req, c.groups)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
	// An injection attempt in a where value is bound, never pasted.
	plan, err := CompileMetrics(m, MetricRequest{Metrics: []string{"revenue"}, Where: map[string]string{"state": "x'; drop table t; --"}}, nil)
	if err != nil || strings.Contains(plan.SQL, "drop table") {
		t.Fatalf("where value leaked into SQL: %v\n%v", err, plan)
	}
}

func TestListMetricsHidesWhatTheCallerMayNotQuery(t *testing.T) {
	m, _ := semManifest(t, func(s string) string { return s })
	names := func(groups []string) string {
		var out []string
		for _, i := range m.ListMetrics(groups) {
			out = append(out, i.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(nil); got != "revenue,units,tax,avg_price" {
		t.Errorf("no groups: %s", got)
	}
	if got := names([]string{"Finance"}); !strings.Contains(got, "profit") {
		t.Errorf("finance: %s", got)
	}
	// A derived metric inherits the requires of its components.
	m.Semantic.Metrics = append(m.Semantic.Metrics, &SemMetric{Name: "leaky", Type: "derived", Expr: "revenue - materials", Status: "certified"})
	if got := names(nil); strings.Contains(got, "leaky") {
		t.Errorf("leaky listed without finance: %s", got)
	}
	for _, i := range m.ListMetrics([]string{"finance"}) {
		if i.Name == "profit" && len(i.Dimensions) != 2 {
			t.Errorf("profit dimensions = %v", i.Dimensions)
		}
	}
}

func TestSnapRangeAndExpr(t *testing.T) {
	f, to, _ := snapRange("2026-12-09", "2026-12-14", "week") // Wed -> Mon, Mon-boundary-up
	if f != "2026-12-07" || to != "2026-12-14" {
		t.Errorf("week snap = %s %s", f, to)
	}
	if _, err := parseMetricExpr("a / (b + 2.5) * c"); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "a +", "a b", "(a", "a; drop", "1.", "A"} {
		if _, err := parseMetricExpr(bad); err == nil {
			t.Errorf("%q should not parse", bad)
		}
	}
}

func TestAggregateOverImportNeedsDeclaredColumns(t *testing.T) {
	base := "manifest: 1\nname: A\nslug: agg-imp\nimports: [sales.facts_v1]\nqueries:\n  - id: r\n    rate_limit: 10/min\n    aggregate:\n      table: facts_v1\n"
	m := mustParse(t, base+"      metrics: [{ fn: count, as: n }]\n")
	if res := Validate(m); res.OK() || !strings.Contains(res.Error(), "declare the columns") {
		t.Fatalf("want declare-columns error, got %v", res.Error())
	}
	m = mustParse(t, base+"      columns: { state: text, amount: bigint }\n      group_by: [state]\n      metrics: [{ fn: sum, column: amount, as: total }]\n")
	if res := Validate(m); !res.OK() {
		t.Fatal(res.Error())
	}
	if !strings.Contains(m.Queries[0].SQL, `from "facts_v1"`) {
		t.Errorf("sql = %s", m.Queries[0].SQL)
	}
	if got := m.ImportColumnDecls()["facts_v1"][0]["amount"]; got != "bigint" {
		t.Errorf("decls = %v", m.ImportColumnDecls())
	}
	own := mustParse(t, aggBase+"queries:\n  - id: r\n    rate_limit: 10/min\n    aggregate: { table: orders, columns: { a: text }, metrics: [{ fn: count, as: n }] }\n")
	if res := Validate(own); res.OK() {
		t.Fatal("columns on an own table must be rejected")
	}
}

func TestCostRulesNeedTheirTablesAndKnownMetrics(t *testing.T) {
	rule := func(s string) string {
		return s + "  cost_rules:\n    - { id: r1, kind: delivery, pool: revenue, driver: units, by: [product_code] }\n"
	}
	m, err := Parse([]byte(rule(semBase)))
	if err != nil {
		t.Fatal(err)
	}
	res := Validate(m)
	if res.OK() || !strings.Contains(res.Error(), "cost_runs") || !strings.Contains(res.Error(), "rule_id") {
		t.Fatalf("expected missing tables/columns, got %v", res.Error())
	}
	m, _ = Parse([]byte(strings.Replace(rule(semBase), "pool: revenue", "pool: nope", 1)))
	if res := Validate(m); res.OK() || !strings.Contains(res.Error(), `unknown metric "nope"`) {
		t.Fatalf("expected unknown metric, got %v", res.Error())
	}
}

func TestCostRuleScheduleValidated(t *testing.T) {
	for sched, bad := range map[string]bool{"": false, "daily": false, "hourly": false, "weekly": true} {
		y := semBase + "  cost_rules:\n    - { id: r1, kind: delivery, pool: revenue, driver: units, by: [product_code], schedule: '" + sched + "' }\n"
		m, err := Parse([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(Validate(m).Error(), "must be hourly or daily"); got != bad {
			t.Errorf("schedule %q: schedule error = %v, want %v", sched, got, bad)
		}
	}
}

func TestFormatValidatedAndRendered(t *testing.T) {
	with := func(measureFmt string) *Result {
		m, err := Parse([]byte(strings.Replace(semBase, "column: gross_revenue_minor }", "column: gross_revenue_minor, format: "+measureFmt+" }", 1)))
		if err != nil {
			t.Fatal(err)
		}
		return Validate(m)
	}
	if !with("{ type: number }").OK() {
		t.Fatalf("baseline with a format must be valid: %v", with("{ type: number }").Error())
	}
	for _, bad := range []string{"{ type: currency }", "{ type: currency, currency: brl }", "{ type: percent, currency: BRL }", "{ type: money }", "{ type: number, decimals: 9 }"} {
		if with(bad).OK() {
			t.Errorf("%s should be rejected", bad)
		}
	}
	if r := with("{ type: currency, currency: BRL, minor: 2 }"); !r.OK() {
		t.Errorf("valid currency: %v", r.Error())
	}
	two, zero := 2, 0
	for _, tc := range []struct {
		f    *SemFormat
		in   any
		want string
	}{
		{&SemFormat{Type: "currency", Currency: "BRL"}, "123456", "BRL 1,234.56"},
		{&SemFormat{Type: "currency", Currency: "BRL"}, float64(-5), "-BRL 0.05"},
		{&SemFormat{Type: "currency", Currency: "JPY", Minor: &zero}, int64(1500), "JPY 1,500"},
		{&SemFormat{Type: "percent"}, 0.255, "25.5%"},
		{&SemFormat{Type: "percent", Decimals: &two}, "0.5", "50.00%"},
		{&SemFormat{Type: "number"}, "1234567.891", "1,234,567.89"},
		{&SemFormat{Type: "number"}, 1200, "1,200"},
		{nil, "1200", "1,200"},
		{&SemFormat{Type: "currency", Currency: "BRL"}, "-0.4", "-BRL 0.00"}, // same sign as Intl
	} {
		if got := tc.f.Format(tc.in); got != tc.want {
			t.Errorf("%+v %v = %q, want %q", tc.f, tc.in, got, tc.want)
		}
	}
}
