package core

import (
	"github.com/flutics/flutics/internal/manifest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAllocateSumsExactlyAndRejectsNoDriver(t *testing.T) {
	cases := []struct {
		pool int64
		w    []int64
		want []int64
	}{
		{100, []int64{1, 1, 1}, []int64{34, 33, 33}},
		{10, []int64{3, 0, 7}, []int64{3, 0, 7}},
		{1, []int64{1, 1}, []int64{1, 0}},
		{9_000_000_000_000_000, []int64{1, 2}, []int64{3_000_000_000_000_000, 6_000_000_000_000_000}}, // no int64 overflow in pool*weight
	}
	for _, c := range cases {
		if got := allocate(c.pool, c.w); !reflect.DeepEqual(got, c.want) {
			t.Errorf("allocate(%d,%v) = %v, want %v", c.pool, c.w, got, c.want)
		}
	}
	if allocate(5, []int64{4611686018427387905, 4611686018427387905}) != nil {
		t.Error("an overflowing weight total must allocate nothing, not panic")
	}
	if _, err := intOf(1234.56); err == nil {
		t.Error("a fractional amount must be rejected, not truncated")
	}
	if allocate(5, []int64{0, 0}) != nil || allocate(5, []int64{-1, 2}) != nil || allocate(-5, []int64{1}) != nil {
		t.Error("zero or negative weights, or a negative pool, must allocate nothing")
	}
}

const costJobApp = `
manifest: 1
name: Cost Job
slug: costjob-t
tables:
  freight:
    columns:
      shipped_on: { type: date, required: true }
      amount: { type: bigint, required: true }
    rls: { select: "true", insert: "true" }
  sales:
    columns:
      product_code: { type: text, required: true }
      state: { type: text, required: true }
      gross: { type: bigint, required: true }
      sold_on: { type: date, required: true }
    rls: { select: "true", insert: "true" }
  cost_entries:
    columns:
      period: { type: date, required: true }
      kind: { type: text, required: true }
      rule_id: { type: text, required: true }
      run_id: { type: text, required: true }
      product_code: { type: text }
      state: { type: text }
      amount_minor: { type: bigint, required: true }
    rls: { select: "has_group('finance')", insert: "has_group('finance')", delete: "has_group('finance')" }
  cost_runs:
    columns:
      run_id: { type: text, required: true }
      rule_id: { type: text, required: true }
      period: { type: date, required: true }
      pool_minor: { type: bigint, required: true }
      driver_total: { type: bigint, required: true }
      entries: { type: int, required: true }
      note: { type: text }
    rls: { select: "true", insert: "has_group('finance')" }
actions:
  - { id: add_freight, kind: insert_data, table: freight, args: { shipped_on: {}, amount: {} }, rate_limit: 1000/min }
  - { id: add_sale, kind: insert_data, table: sales, args: { product_code: {}, state: {}, gross: {}, sold_on: {} }, rate_limit: 1000/min }
semantic:
  models:
    - name: freight
      table: freight
      dimensions: [{ name: shipped_on, type: time, grain: day }]
      measures: [{ name: freight_minor, agg: sum, column: amount }]
      time: shipped_on
    - name: sales
      table: sales
      dimensions:
        - { name: product_code, type: categorical }
        - { name: state, type: categorical }
        - { name: sold_on, type: time, grain: day }
      measures: [{ name: gross_minor, agg: sum, column: gross }]
      time: sold_on
  metrics:
    - { name: freight_total, type: simple, measure: freight_minor, requires: [finance] }
    - { name: revenue, type: simple, measure: gross_minor }
  cost_rules:
    - { id: delivery_by_revenue, kind: delivery, pool: freight_total, driver: revenue, by: [product_code, state] }
`

func TestCostRunAllocatesIdempotentlyAndRecordsGaps(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, costJobApp)
	must(t, err)
	app := res.App.ID
	rt, err := f.s.runtimeFor(ctx, app)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	fin := *alice
	fin.Groups = append(append([]string{}, alice.Groups...), "finance")
	act := func(id *Identity, a string, args map[string]any) {
		_, err := f.s.RunAction(ctx, app, a, args, id, nil)
		must(t, err)
	}
	act(alice, "add_freight", map[string]any{"shipped_on": "2026-11-04", "amount": 60})
	act(alice, "add_freight", map[string]any{"shipped_on": "2026-11-20", "amount": 40})
	act(alice, "add_freight", map[string]any{"shipped_on": "2026-10-31", "amount": 5000}) // another month
	for _, s := range [][2]string{{"p1", "RJ"}, {"p1", "SP"}, {"p2", "MG"}} {
		act(alice, "add_sale", map[string]any{"product_code": s[0], "state": s[1], "gross": 500, "sold_on": "2026-11-10"})
	}
	run := func(id *Identity, args map[string]any) (*Result, error) {
		return f.s.RunAction(ctx, app, "metrics.cost_run", args, id, nil)
	}
	sum := func() (n int, total int64) {
		must(t, f.s.DB.QueryRow(ctx, `select count(*), coalesce(sum(amount_minor),0) from `+manifest.QuoteIdent(rt.Schema)+`.cost_entries where deleted_at is null`).Scan(&n, &total))
		return
	}
	// Without finance the pool metric is refused and nothing is written.
	if _, err := run(alice, map[string]any{"period": "2026-11-01"}); err == nil || !strings.Contains(err.Error(), "finance") {
		t.Fatalf("non-finance run: %v", err)
	}
	if _, err := run(&fin, map[string]any{"period": "2026-11-15"}); status(err) != 400 {
		t.Fatalf("mid-month period: %v", err)
	}
	for i := 0; i < 2; i++ { // the second run replaces, never duplicates
		r, err := run(&fin, map[string]any{"period": "2026-11-01"})
		must(t, err)
		if r.Rows[0]["pool_minor"] != int64(100) || r.Rows[0]["entries"] != 3 || r.Rows[0]["note"] != "" {
			t.Fatalf("run %d: %v", i, r.Rows)
		}
		if n, total := sum(); n != 3 || total != 100 {
			t.Fatalf("run %d: %d rows, total %d", i, n, total)
		}
	}
	// December has neither freight nor sales: no rows, and the gap is on record.
	r, err := run(&fin, map[string]any{"period": "2026-12-01", "rule": "delivery_by_revenue"})
	must(t, err)
	if r.Rows[0]["entries"] != 0 || !strings.Contains(r.Rows[0]["note"].(string), "no pool data") {
		t.Fatalf("december: %v", r.Rows)
	}
	if _, err := run(&fin, map[string]any{"period": "2026-11-01", "rule": "nope"}); status(err) != 404 {
		t.Fatalf("unknown rule: %v", err)
	}
	var runs int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.cost_runs`).Scan(&runs))
	if runs != 3 {
		t.Fatalf("cost_runs = %d, want 3", runs)
	}
}

func TestMetricsAgentNoneRefusesOnlyAgentCalls(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, strings.Replace(costJobApp, "\ntables:", "\nagent: none\ntables:", 1))
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	if _, err := f.s.RunQuery(WithAgentCall(ctx), res.App.ID, "metrics.list", nil, alice); status(err) != 403 {
		t.Fatalf("agent call: %v", err)
	}
	if _, err := f.s.RunQuery(ctx, res.App.ID, "metrics.list", nil, alice); err != nil {
		t.Fatalf("a non-agent call must still work: %v", err)
	}
}

func TestCostRunAuditedAndQuotaLimited(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, costJobApp)
	must(t, err)
	app := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	fin := *alice
	fin.Groups = append(append([]string{}, alice.Groups...), "finance")
	run := func() error {
		_, err := f.s.RunAction(ctx, app, "metrics.cost_run", map[string]any{"period": "2026-11-01"}, &fin, nil)
		return err
	}
	var n int
	audits := func() int {
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'metrics.cost_run' and workspace_id = $1 and actor_id = $2`, f.wsA.ID, fin.UserID).Scan(&n))
		return n
	}
	before := audits()
	must(t, run())
	if got := audits(); got != before+1 {
		t.Fatalf("audit rows %d -> %d, want one more", before, got)
	}
	// A refused run (not finance) is not audited as a run.
	if _, err := f.s.RunAction(ctx, app, "metrics.cost_run", map[string]any{"period": "2026-11-01"}, alice, nil); err == nil {
		t.Fatal("non-finance run succeeded")
	}
	if audits() != before+1 {
		t.Fatal("a refused run was audited as a run")
	}
	// The workspace actions-per-minute quota applies.
	mustSetQuota(t, f.s, "workspace", f.wsA.ID, QuotaActionsPerMinute, 1)
	var qerr error
	for i := 0; i < 3 && qerr == nil; i++ {
		qerr = run()
	}
	if status(qerr) != 429 {
		t.Fatalf("over quota: %v", qerr)
	}
}

func TestCostScheduleRunsScheduledRulesAsSystem(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, strings.Replace(costJobApp, "by: [product_code, state] }", "by: [product_code, state], schedule: daily }", 1))
	must(t, err)
	app := res.App.ID
	rt, err := f.s.runtimeFor(ctx, app)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	act := func(a string, args map[string]any) {
		_, err := f.s.RunAction(ctx, app, a, args, alice, nil)
		must(t, err)
	}
	act("add_freight", map[string]any{"shipped_on": "2026-11-04", "amount": 100})
	act("add_sale", map[string]any{"product_code": "p1", "state": "RJ", "gross": 500, "sold_on": "2026-11-10"})
	sum := func() (n int, total int64) {
		must(t, f.s.DB.QueryRow(ctx, `select count(*), coalesce(sum(amount_minor),0) from `+manifest.QuoteIdent(rt.Schema)+`.cost_entries where deleted_at is null`).Scan(&n, &total))
		return
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	must(t, f.s.runCostSchedule(ctx, "hourly", now)) // the rule is daily: nothing runs
	if n, _ := sum(); n != 0 {
		t.Fatalf("hourly tick ran a daily rule: %d rows", n)
	}
	for i := 0; i < 2; i++ { // November is the previous month; a repeat replaces, never duplicates
		must(t, f.s.runCostSchedule(ctx, "daily", now))
		if n, total := sum(); n != 1 || total != 100 {
			t.Fatalf("tick %d: %d rows, total %d", i, n, total)
		}
	}
	var runs, audits int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.cost_runs`).Scan(&runs))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'metrics.cost_run' and workspace_id = $1 and actor_id is null and actor_kind = 'service'`, f.wsA.ID).Scan(&audits))
	if runs != 4 || audits != 4 { // two periods x two ticks
		t.Fatalf("cost_runs = %d, system audits = %d, want 4 and 4", runs, audits)
	}
}

func TestMetricsFlagUnallocatedAndMissingDriverCosts(t *testing.T) {
	app := strings.Replace(costJobApp, "  metrics:\n", "  metrics:\n    - { name: costs_total, type: simple, measure: cost_minor }\n", 1)
	app = strings.Replace(app, "  models:\n", "  models:\n    - name: costs\n      table: cost_entries\n      dimensions: [{ name: period, type: time, grain: month }]\n      measures: [{ name: cost_minor, agg: sum, column: amount_minor }]\n      time: period\n", 1)
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, app)
	must(t, err)
	id := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)
	fin := *alice
	fin.Groups = append(append([]string{}, alice.Groups...), "finance")
	warnings := func(op, metric, from, to string) []string {
		t.Helper()
		r, err := f.s.RunQuery(ctx, id, "metrics."+op, map[string]any{"metrics": []string{metric}, "time": map[string]any{"from": from, "to": to, "grain": "month"}}, &fin)
		must(t, err)
		w, _ := r.Metric["lineage"].(map[string]any)["warnings"].([]string)
		return w
	}
	has := func(ws []string, sub string) bool {
		for _, w := range ws {
			if strings.Contains(w, sub) {
				return true
			}
		}
		return false
	}
	for _, op := range []string{"query", "explain"} {
		if w := warnings(op, "costs_total", "2026-11-01", "2026-12-01"); !has(w, "2026-11: unallocated") {
			t.Fatalf("%s before any run: %v", op, w)
		}
	}
	// Other metrics carry no cost coverage.
	if w := warnings("query", "revenue", "2026-11-01", "2026-12-01"); has(w, "cost rule") {
		t.Fatalf("revenue flagged: %v", w)
	}
	_, err = f.s.RunAction(ctx, id, "add_freight", map[string]any{"shipped_on": "2026-11-04", "amount": 100}, alice, nil)
	must(t, err)
	_, err = f.s.RunAction(ctx, id, "add_sale", map[string]any{"product_code": "p1", "state": "RJ", "gross": 500, "sold_on": "2026-11-10"}, alice, nil)
	must(t, err)
	run := func(period string) {
		_, err := f.s.RunAction(ctx, id, "metrics.cost_run", map[string]any{"period": period}, &fin, nil)
		must(t, err)
	}
	run("2026-11-01")
	if w := warnings("query", "costs_total", "2026-11-01", "2026-12-01"); has(w, "cost rule") {
		t.Fatalf("allocated month flagged: %v", w)
	}
	run("2026-12-01") // no freight, no sales in December
	if w := warnings("query", "costs_total", "2026-11-01", "2027-01-01"); !has(w, "2026-12: nothing allocated, the pool has no data") || has(w, "2026-11") {
		t.Fatalf("gap month: %v", w)
	}
	if w := warnings("explain", "costs_total", "2026-11-01", "2027-02-01"); !has(w, "2027-01: unallocated") {
		t.Fatalf("unrun month: %v", w)
	}
}

func TestCostCoverageSaysWhenTheRangeIsTooWide(t *testing.T) {
	app := strings.Replace(costJobApp, "  metrics:\n", "  metrics:\n    - { name: costs_total, type: simple, measure: cost_minor }\n", 1)
	app = strings.Replace(app, "  models:\n", "  models:\n    - name: costs\n      table: cost_entries\n      dimensions: [{ name: period, type: time, grain: month }]\n      measures: [{ name: cost_minor, agg: sum, column: amount_minor }]\n      time: period\n", 1)
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, app)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	r, err := f.s.RunQuery(ctx, res.App.ID, "metrics.explain", map[string]any{"metrics": []string{"costs_total"}, "time": map[string]any{"from": "2020-01-01", "to": "2027-01-01", "grain": "month"}}, alice)
	must(t, err)
	lin := r.Metric["lineage"].(map[string]any)
	if lin["complete"] != false || !strings.Contains(strings.Join(lin["warnings"].([]string), "|"), "first 36 months") {
		t.Fatalf("lineage: %v", lin)
	}
}

func TestMetricFormatIsReturnedByListAndQuery(t *testing.T) {
	app := strings.Replace(costJobApp, "{ name: gross_minor, agg: sum, column: gross }", "{ name: gross_minor, agg: sum, column: gross, format: { type: currency, currency: BRL, minor: 2 } }", 1)
	app = strings.Replace(app, "  metrics:\n", "  metrics:\n    - { name: gross_pct, type: ratio, numerator: revenue, denominator: revenue, format: { type: percent } }\n", 1)
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, app)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	fmtOf := func(r *Result, name string) *manifest.SemFormat {
		for _, m := range r.Metric["lineage"].(map[string]any)["metrics"].([]map[string]any) {
			if m["name"] == name {
				f, _ := m["format"].(*manifest.SemFormat)
				return f
			}
		}
		return nil
	}
	q, err := f.s.RunQuery(ctx, res.App.ID, "metrics.explain", map[string]any{"metrics": []string{"revenue", "gross_pct"}}, alice)
	must(t, err)
	if c := fmtOf(q, "revenue"); c == nil || c.Type != "currency" || c.Currency != "BRL" {
		t.Fatalf("revenue inherits its measure's format: %+v", c)
	}
	if p := fmtOf(q, "gross_pct"); p == nil || p.Type != "percent" {
		t.Fatalf("metric format: %+v", p)
	}
	l, err := f.s.RunQuery(ctx, res.App.ID, "metrics.list", nil, alice)
	must(t, err)
	for _, m := range l.Metric["metrics"].([]manifest.MetricInfo) {
		if m.Name == "revenue" && (m.Format == nil || m.Format.Currency != "BRL") {
			t.Fatalf("list: %+v", m)
		}
	}
}
