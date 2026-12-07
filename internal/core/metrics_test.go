package core

import (
	"fmt"
	"strings"
	"testing"
)

const metricsSrc = `
manifest: 1
name: Sales Src
slug: sales-src
tables:
  lines:
    columns:
      product_code: { type: text, required: true }
      state: { type: text, required: true }
      qty: { type: int, required: true }
      gross: { type: bigint, required: true }
      ordered_on: { type: date, required: true }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id()"
      insert: "owner_id = current_user_id()"
actions:
  - id: add_line
    kind: insert_data
    table: lines
    args: { product_code: {}, state: {}, qty: {}, gross: {}, ordered_on: {} }
    rate_limit: 1000/min
exports:
  - name: line_facts_v1
    visibility: public
    sql: select product_code, state, qty, gross as gross_revenue_minor, ordered_on from lines
    columns: { product_code: text, state: text, qty: int, gross_revenue_minor: bigint, ordered_on: date }
`

const metricsApp = `
manifest: 1
name: Metrics
slug: metrics-t
imports: [sales-src.line_facts_v1]
tables:
  cost_entries:
    columns:
      period: { type: date, required: true }
      kind: { type: text, required: true }
      product_code: { type: text }
      state: { type: text }
      amount_minor: { type: bigint, required: true }
    rls:
      select: "has_group('finance')"
      insert: "true"
actions:
  - id: add_cost
    kind: insert_data
    table: cost_entries
    args: { period: {}, kind: {}, product_code: {}, state: {}, amount_minor: {} }
    rate_limit: 1000/min
semantic:
  models:
    - name: sales_lines
      table: line_facts_v1
      columns: { product_code: text, state: text, ordered_on: date, gross_revenue_minor: bigint, qty: int }
      dimensions:
        - { name: product_code, type: categorical }
        - { name: state, type: categorical }
        - { name: ordered_on, type: time, grain: day }
      measures:
        - { name: revenue_minor, agg: sum, column: gross_revenue_minor }
        - { name: units, agg: sum, column: qty }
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
    - { name: units, type: simple, measure: units, status: certified }
    - { name: delivery, type: simple, measure: cost_minor, where: { kind: delivery }, requires: [finance] }
    - { name: avg_price, type: ratio, numerator: revenue, denominator: units }
    - { name: profit, type: derived, expr: "revenue - delivery", requires: [finance], status: certified }
`

func TestMetricsAcrossAppsKeepRLSAndFailClosed(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, metricsSrc)
	must(t, err)
	res, err := f.publish(t, f.wsA, f.owner, metricsApp)
	must(t, err)
	srcApp, app := "", res.App.ID
	{
		a, err := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "sales-src")
		must(t, err)
		srcApp = a.ID
	}
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	fin := *alice
	fin.Groups = append(append([]string{}, alice.Groups...), "finance")
	line := func(id *Identity, p, st string, qty, gross int, on string) {
		_, err := f.s.RunAction(ctx, srcApp, "add_line", map[string]any{"product_code": p, "state": st, "qty": qty, "gross": gross, "ordered_on": on}, id, nil)
		must(t, err)
	}
	cost := func(id *Identity, kind, p, st string, amt int) {
		_, err := f.s.RunAction(ctx, app, "add_cost", map[string]any{"period": "2026-11-01", "kind": kind, "product_code": p, "state": st, "amount_minor": amt}, id, nil)
		must(t, err)
	}
	line(alice, "p1", "SP", 2, 1000, "2026-11-03")
	line(alice, "p1", "RJ", 1, 400, "2026-11-20")
	line(bob, "p1", "SP", 100, 99999, "2026-11-05") // hidden from alice by the exporter's RLS
	cost(&fin, "delivery", "p1", "SP", 150)
	cost(&fin, "materials", "p1", "SP", 9999) // other kind, ignored by delivery
	// A cost for a group that has no sales row must still appear (full join).
	cost(&fin, "delivery", "p2", "MG", 70)

	q := func(id *Identity, op string, args map[string]any) (*Result, error) {
		return f.s.RunQuery(ctx, app, "metrics."+op, args, id)
	}
	by := map[string]any{"metrics": []any{"revenue", "avg_price"}, "group_by": []any{"product_code", "state"}}
	r, err := q(alice, "query", by)
	must(t, err)
	got := map[string]string{}
	for _, row := range r.Rows {
		got[fmt.Sprint(row["product_code"], row["state"])] = fmt.Sprint(row["revenue"], "/", row["avg_price"])
	}
	if len(got) != 2 || got["p1SP"] != "1000/500" || got["p1RJ"] != "400/400" {
		t.Fatalf("alice sees %v (bob's rows must be hidden)", got)
	}
	if r.Metric["lineage"] == nil {
		t.Fatal("lineage missing")
	}

	// profit needs finance: refused (not silently partial) without it.
	profit := map[string]any{"metrics": []any{"profit"}, "group_by": []any{"product_code", "state"}}
	if _, err := q(alice, "query", profit); status(err) != 400 || !strings.Contains(err.Error(), "finance") {
		t.Fatalf("no finance: %v", err)
	}
	r, err = q(&fin, "query", profit)
	must(t, err)
	profits := map[string]string{}
	for _, row := range r.Rows {
		profits[fmt.Sprint(row["product_code"], row["state"])] = fmt.Sprint(row["profit"])
	}
	// p1SP: 1000-150, p1RJ: 400-0, p2MG (cost only): 0-70
	if profits["p1SP"] != "850" || profits["p1RJ"] != "400" || profits["p2MG"] != "-70" || len(profits) != 3 {
		t.Fatalf("profit = %v", profits)
	}

	// A finance user who is not allowed to see the cost rows by RLS would still be
	// refused by `requires`; bob (no finance) is too.
	if _, err := q(bob, "query", profit); status(err) != 400 {
		t.Fatalf("bob: %v", err)
	}

	// list hides metrics the caller may not query; explain returns SQL, never RLS text.
	l, err := q(alice, "list", nil)
	must(t, err)
	if s := fmt.Sprint(l.Metric["metrics"]); strings.Contains(s, "profit") || !strings.Contains(s, "revenue") {
		t.Fatalf("alice list = %s", s)
	}
	e, err := q(&fin, "explain", profit)
	must(t, err)
	sql := fmt.Sprint(e.Metric["sql"])
	if !strings.Contains(sql, "full outer join") || strings.Contains(sql, "has_group") || strings.Contains(sql, "current_user_id") {
		t.Fatalf("explain sql = %s", sql)
	}

	// Caps: the limit is applied to the combined query and reported.
	r, err = q(alice, "query", map[string]any{"metrics": []any{"revenue"}, "group_by": []any{"state"}, "limit": 1})
	must(t, err)
	if r.RowCount != 1 || !r.Truncated {
		t.Fatalf("limit 1: rows=%d truncated=%v", r.RowCount, r.Truncated)
	}
	// Unknown fields and operations are rejected.
	if _, err := q(alice, "query", map[string]any{"metrics": []any{"revenue"}, "sql": "select 1"}); status(err) != 400 {
		t.Fatalf("unknown field: %v", err)
	}
	shared := *alice
	shared.Kind = "shared"
	if _, err := q(&shared, "query", by); status(err) != 403 {
		t.Fatalf("share recipient: %v", err)
	}
	if _, err := q(alice, "drop", nil); status(err) != 404 {
		t.Fatalf("unknown op: %v", err)
	}
}

func TestPublishChecksDeclaredImportColumns(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, metricsSrc)
	must(t, err)
	bad := strings.Replace(metricsApp, "qty: int }", "qty: int, missing: int }", 1)
	if _, err := f.publish(t, f.wsA, f.owner, bad); status(err) != 422 || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("undeclared export column: %v", err)
	}
	bad = strings.Replace(metricsApp, "ordered_on: date, gross_revenue_minor: bigint", "ordered_on: timestamp, gross_revenue_minor: bigint", 1)
	if _, err := f.publish(t, f.wsA, f.owner, bad); status(err) != 422 {
		t.Fatalf("wrong export column type: %v", err)
	}
}
