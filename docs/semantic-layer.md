# Semantic layer

Status: v1 built (parsing, validation, compilation, `query_metrics`, SDK `<Metric>`, the cost-allocation job), on the `aggregate:` queries of PR #124 (merged). See [Implementation notes](#implementation-notes-v1) for where the build differs from this design.

Goal: the chat agent answers "What is total profit per product per state?" with governed metrics instead of writing SQL, and the same metrics later feed pricing suggestions.

## Decisions

1. **No new engine and no sidecar in v1.** Metrics are declared in YAML that follows MetricFlow naming (semantic models, entities, dimensions, measures, simple/ratio/derived metrics). Go compiles them onto the `aggregate:` engine from #124. The result is an ordinary query: it runs under the app's restricted role with the caller's RLS and the server's row and byte caps.
2. **Costs are rows, not formulas.** Labor by production time, fixed costs by a driver, CAC, materials and delivery are computed by an allocation job that writes rows into a shared `cost_entries` table. A metric only sums rows. The allocation arithmetic is therefore stored, inspectable and re-runnable, and never hides inside a metric.
3. **MetricFlow as a sidecar is a documented later option** for multi-hop joins and cumulative metrics, reusing the same YAML (see [Later: MetricFlow sidecar](#later-metricflow-sidecar)).
4. **Fail closed.** RLS filters rows silently, so a user who cannot see the cost rows would get an overstated profit. A metric names the groups it needs and is refused, not partially computed, without them.

## What exists today

| Piece | Finding |
| --- | --- |
| `aggregate:` (#124) | One table per query. `group_by`, one date bucket (day, week, month), metrics `count/sum/avg/min/max` over a column, filters that compare a column with a declared arg (an omitted optional arg disables the filter). Compiled at publish to a plain `SELECT … LIMIT` (default 1000, max 10000). Columns and names are validated against the manifest; identifiers are quoted, values are bound args. Postgres only. |
| Sharing | Tables are private to their app. Another app reads `visibility: public` tables or `exports:` views (`_v1` contracts, `protected` needs a grant) through `imports:`. Importers get `SELECT` on export views only; end-user RLS still applies. |
| Runtime | Every app query runs `SET LOCAL ROLE app_<id>` with `flutics.user_id`, `user_email`, `groups`, `user_kind` and `org_id` set (`internal/core/runtime.go`), so RLS predicates (`has_group(...)`, `current_user_id()`) apply. |
| Agent access | `internal/agenttools` turns exposed queries into MCP tools (`<app>__<id>`); `run_query`, `describe_app`, `get_app` exist. The registry never returns SQL or RLS expressions. Default exposure is read-only. |
| Actions from outside | An action with `hook: {secret}` runs for a signed `POST …/hooks/{id}` as `current_user_kind() = 'hook'`, with no user. There is no scheduler in the manifest. |

The business hub (`flutics-apps`): Sales (orders, order lines, products, BOM, accounts, addresses, opportunities), Inventory (items with `std_cost_minor`, stock movements with `unit_cost_minor`, supplier prices, purchase lines), Billing (invoices, payments), Marketing (campaigns, `channel_metrics.spend_minor`), Production (work orders, stations, downtime), People (people, time off), Shipping (shipments with `freight_minor`, `destination_uf`, carriers). There is no finance or payables app. Amounts are `bigint` minor units, mostly BRL.

## Model

A `semantic:` block in the manifest of the app that owns the metric. It sits on the app's own tables or on imported export views, never on another app's private table. **Engine gap (closed):** `aggregate:` now also accepts an imported export as `table:` with its declared `columns:` (name and type), checked against the exporter's declared export columns at publish.

```yaml
semantic:
  models:
    - name: sales_lines
      table: sales_line_facts_v1          # a table, or an imported export view
      entities:
        - { name: product, type: foreign, column: product_code }
      dimensions:
        - { name: product_code, type: categorical }
        - { name: state, type: categorical }           # delivery state (UF)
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
        - { name: kind, type: categorical }            # materials | cac | labor | fixed | delivery
        - { name: period, type: time, grain: month }
      measures:
        - { name: cost_minor, agg: sum, column: amount_minor }
      time: period
```

Rules:

- Field names follow MetricFlow (`semantic_models`, `entities`, `dimensions`, `measures`, `agg`, `type_params`). The differences are listed once: `table:` instead of `model: ref(...)`, `grain` instead of `type_params.time_granularity`, and a measure is `agg` + `column` only. A generator can emit the MetricFlow form (see the sidecar section). We do not claim OSI conformance: OSI (now Apache Ossie, incubating) has a draft 0.2 spec and young converters, so an OSI exporter is a later, separate step.
- v1 joins are by shared dimension name, not by entity traversal: every dimension in a query must exist, with the same name and type, in every model that supplies a requested measure; otherwise the query is refused with the missing dimension named. Entities are declared now so the sidecar can use them later.
- Validation at publish: table or export exists and is imported, columns exist, `sum/avg` need numeric columns, names are lowercase identifiers, one currency per metric (a metric over money columns declares `currency` or the model has a `currency` dimension that must be filtered).
- Measure expressions (`qty * price`) are out of v1. A fact view precomputes them (`gross_revenue_minor`: the amount charged per line, tax included; the view adds `tax_minor` when the source line total excludes it). Revenue is gross of tax and `tax` is subtracted once, as the profit definition asks.

## Metrics

```yaml
  metrics:
    - { name: revenue,      type: simple,  measure: revenue_minor }
    - { name: units,        type: simple,  measure: units }
    - { name: tax,          type: simple,  measure: tax_minor }
    - { name: materials,    type: simple,  measure: cost_minor, where: { kind: materials } }
    - { name: cac,          type: simple,  measure: cost_minor, where: { kind: cac } }
    - { name: labor,        type: simple,  measure: cost_minor, where: { kind: labor } }
    - { name: fixed_costs,  type: simple,  measure: cost_minor, where: { kind: fixed } }
    - { name: delivery,     type: simple,  measure: cost_minor, where: { kind: delivery } }
    - { name: avg_sales_price, type: ratio, numerator: revenue, denominator: units }
    - name: total_profit
      type: derived
      expr: revenue - tax - materials - cac - labor - fixed_costs - delivery
    - { name: unit_profit,  type: ratio, numerator: total_profit, denominator: units }
    - name: profit_before_labor_fixed     # v1: what the data supports today
      type: derived
      expr: revenue - tax - materials - cac - delivery
```

| Type | v1 | Meaning |
| --- | --- | --- |
| simple | yes | one measure, optional equality `where` on dimensions |
| ratio | yes | numerator and denominator metrics; `nullif` on the denominator |
| derived | yes | `+ - * /` and parentheses over other metrics, parsed in Go (never pasted into SQL) |
| cumulative | no | running totals over a window; needs window SQL the aggregate engine does not emit. Sidecar later. |

## Cost allocation

Allocation is a job, and its output is data.

```yaml
  cost_rules:
    - id: delivery_by_revenue
      kind: delivery
      pool: { source: order_shipments_v1, amount: freight_minor }
      driver: { source: sales_line_facts_v1, amount: gross_revenue_minor }   # share of the order's revenue
    - id: labor_by_production_minutes
      kind: labor
      pool: { source: payroll_costs_v1, amount: amount_minor }             # per month
      driver: { source: production_time_v1, amount: minutes }              # per product x state x month
    - id: fixed_by_machine_minutes
      kind: fixed
      pool: { source: cost_ledger_v1, amount: amount_minor, where: { class: fixed } }
      driver: { source: production_time_v1, amount: minutes }
    - id: cac_blended
      kind: cac
      pool: { source: marketing_spend_v1, amount: spend_minor }
      driver: { source: new_customer_orders_v1, amount: gross_revenue_minor }
    - id: materials_actual_or_standard
      kind: materials
      pool: { source: material_cost_v1, amount: amount_minor }             # ship movements' unit_cost, else BOM x std cost
      driver: { source: material_cost_v1, amount: units }                  # already at product x state x month: share is 1
```

The job, for one `period` (month) and rule:

1. Reads pool and driver from the imported views, at product x state x month.
2. Writes `amount = pool * driver_share` (integer minor units, remainder to the largest share so the rows sum exactly to the pool) into `cost_entries`.
3. Replaces the previous rows for `(rule_id, period)` in one transaction and records `run_id`, pool total, driver total and `ran_at` in `cost_runs`. Re-running is idempotent: `cost_run` takes an advisory lock per `(rule_id, period)`, and a unique index on `(rule_id, period, product_code, state, order_line_id)` makes a concurrent or repeated run fail instead of duplicating rows.

`cost_entries`: `period date, kind, product_code, state, amount_minor bigint, currency, rule_id, run_id, order_line_id uuid null`. RLS: select for the finance and owner groups; no insert, update or delete policy for anyone, so rows are written only through `cost_run`.

How it runs: one SQL function `cost_run(period)` marked `SECURITY DEFINER`, which therefore bypasses `cost_entries` RLS and must authorize itself: it raises unless `has_group('finance') or current_user_kind() = 'hook'`. Two actions call it, because a `hook:` action is callable by the signed webhook and nobody else: `run_cost_rules` (`require: finance`, the month-close button) and `run_cost_rules_hook` (`hook: {secret}`, for an external cron). The built version has no SQL function or hook: see "Native schedule" in the implementation notes. The job runs with no user, so each exporter must grant `current_user_kind() = 'hook'` `SELECT` on the allocation input views only; that is an explicit per-export decision.

A period with no pool or driver rows writes no rows and records the gap in `cost_runs`, so "no labor data" is visible rather than a silent zero.

## Compilation

`query_metrics` receives metrics, dimensions, a time range and grain, and `where`. Go compiles in four steps:

1. **Resolve.** Each metric expands to its measures. Ratio and derived metrics expand recursively; cycles are rejected at publish.
2. **Plan.** Group the measures by model. Every requested dimension must exist in each model used (see Model).
3. **Aggregate.** Each model becomes one `aggregate:` compilation (`table`, `group_by`, `bucket`, `metrics`, filters). The `where` of a simple metric becomes a filter on the model's aggregate with a bound value. This is the engine from #124, with two changes: its metric `as` names and filters come from the plan, not from a manifest `queries:` entry, and the per-aggregate `limit` is dropped (a limit before the join would truncate each side separately and drop product x state groups). The limit and the byte cap apply to the outer combined query, which also sets `truncated`.
4. **Combine.** The aggregates join with `FULL OUTER JOIN` on the dimension columns, `coalesce` on the keys. Ratio and derived metrics become an outer `select` with `nullif` on every divisor. Joining already-aggregated subqueries means a fact is never joined to another fact, so no row fans out.

Sketch for profit per product per state, month grain (generated, never hand-written):

```sql
select coalesce(s.product_code, c.product_code) as product_code,
       coalesce(s.state, c.state)               as state,
       s.revenue - s.tax - c.materials - c.cac - c.labor - c.fixed_costs - c.delivery as total_profit
from (select product_code, state, sum(gross_revenue_minor) revenue, sum(tax_minor) tax
      from sales_line_facts_v1 where (:from is null or ordered_on >= :from) and (:to is null or ordered_on < :to)
      group by 1, 2) s
full outer join
     (select product_code, state,
             sum(amount_minor) filter (where kind = 'materials') materials, ...
      from cost_entries where (:from is null or period >= :from) and (:to is null or period < :to)
      group by 1, 2) c
  using (product_code, state)
limit 1001   -- outer limit + 1 row, to detect truncation
```

(A measure with a `where` becomes a `filter (where …)` aggregate when its model is shared with sibling measures. Missing sides are `coalesce(…, 0)` for costs and surfaced as coverage warnings, below.)

Always under the caller's RLS: the SQL runs through the same runtime path as any query. It reads only the metric app's own tables and imported export views. Quoted identifiers, bound args and the allow-listed expression grammar mean no user text reaches the SQL. Limits and byte caps apply on top; a result that hits a cap is marked `truncated`.

Time: the grain is `day|week|month` (what the engine supports); the query's range is snapped outward to grain boundaries (`from` down, `to` up) before it binds `:from` and `:to` as half-open on each model's `time` dimension, so a mid-month `from` cannot keep a whole cost month against half a sales month. The snapped range is echoed in `lineage.range`. A metric whose models disagree on the time dimension grain is bucketed to the coarser one.

## Interfaces

**MCP `query_metrics`** (one tool, three operations):

- `list`: certified metrics the caller may query, each with description, owner, version, unit, and the dimensions available (the intersection across its measures' models).
- `query`: `{ metrics, group_by, where, time: {from, to, grain}, limit }`. Returns columns, rows, `truncated`, and `lineage`.
- `explain`: the same input; returns the plan and the generated SQL without running it. This is the one place SQL is returned. It contains no RLS expressions, is generated from the metric (not hand-written), and is only available for metrics the caller may query.

**Chatbot use.** The server instructions and the tool description tell the model to go `op=list` (names, status, dimensions), then `op=query`, then `op=explain` only to show how a number is built; to cite metric names, status, period (the lineage range, when the query set `time`) and every `lineage.warnings` entry; to state the `formatted` strings; and never to add up money from `run_query` or `export_csv` rows when a metric exists. Example: "profit per product per state" is `metrics: [total_profit], group_by: [product, state]`.

**Pricing hints.** `op=query` also takes `pricing: {revenue, cost, target_margin}`, naming two queried metrics in the same unit and a target margin as a fraction (`0.3` = 30%). The result gains `pricing` (one object per row, same order) and `pricing_note`:

| Field | Meaning |
| --- | --- |
| `margin_pct` | `(revenue - cost) / revenue`, a fraction |
| `required_revenue` | `cost / (1 - target_margin)`, the revenue that reaches the target at today's volume and cost (minor units for money) |
| `price_change_pct` | `required_revenue / revenue - 1`; positive means raise the price |

Rows with null or zero revenue or cost get nulls (a missing cost side is zero, not free). `pricing` with `explain` or `list` is rejected. "Which product should I reprice" is `metrics: [revenue, materials], group_by: [product], pricing: {revenue: revenue, cost: materials, target_margin: 0.3}`, then rank by `price_change_pct`. Elasticity is not modelled: the answer must say demand may fall when price rises. For per-unit price, query a `ratio` metric such as `avg_sales_price` next to `unit_cost` and apply the same formula.

It is exposed like other agent tools: subject to the app's `agent:` setting (`agent: none` refuses every `query_metrics` MCP op; like `export_csv`, the marker comes from the MCP client), token scopes and workspace switches. A hosted `/mcp` and the CLI `flutics mcp` get it from the same registry.

**API:** `GET /api/v1/workspaces/{ws}/metrics`, `POST /api/v1/workspaces/{ws}/metrics/query`, `POST …/metrics/explain`. The MCP tool calls these.

**SDK (v2):** `useMetric({ metric, by, time, where })`, `<Metric metric="total_profit" />` and `<Chart metric="total_profit" by="state" />`, built on the same API and antd charts the shell already uses.

## Governance and lineage

- **Owner.** Each metric has `owners` (users or groups), taken from the app's `owners` unless overridden. The owner changes the definition; others only query.
- **Version.** Names carry a version suffix like exports (`total_profit_v1`). A change in meaning (a new cost component, a different driver) is a new version; the old one stays until deprecated. A clarification is a patch in the same version and only the manifest's `version` changes. Publishing shows the metric diff.
- **Status.** `draft | certified | deprecated`. The agent lists and queries only `certified` metrics unless the user names a draft one, and a draft answer says so.
- **Access.** `requires: [finance]` lists groups; a metric also needs `SELECT` on every model it touches. The pre-flight check refuses with the missing component named, instead of returning a partial number.
- **Coverage.** For each cost kind, the result carries the visible row count and sum in the range and compares them with the pool and driver totals recorded in `cost_runs` for those periods. A component with zero rows, or whose visible sum is below the recorded total (RLS hid rows that the privilege check cannot see), is reported and the answer is marked `incomplete`. That check needs `cost_runs` readable by every metric user (totals only, no rows).

Lineage returned with every `query` and rendered by the chat agent under the answer:

```json
{
  "metric": "total_profit_v1", "status": "certified", "owner": "group:finance",
  "definition": "revenue - tax - materials - cac - labor - fixed_costs - delivery",
  "components": [
    { "metric": "revenue",   "source": "sales.order_lines_v1 → sales_line_facts_v1", "rows": 1840 },
    { "metric": "delivery",  "source": "cost_entries kind=delivery", "rule": "delivery_by_revenue", "run": "2026-12-01T…", "rows": 212 },
    { "metric": "labor",     "source": "cost_entries kind=labor", "rows": 0, "warning": "no data for 2026-11" }
  ],
  "range": { "from": "2026-11-01", "to": "2026-12-01", "grain": "month" },
  "currency": "BRL", "as_of": "2026-12-07T09:12:00Z", "truncated": false, "complete": false
}
```

The agent prompt rule: state the metric name and version, the range, anything in `warnings`, and never present an `incomplete` total as the total profit.

## Worked example

**Question.** "What is total profit per product per state?" In v1 the agent calls `query_metrics list`, finds `profit_before_labor_fixed_v1` (certified, owner finance) and a draft `total_profit_v1`, tells the user which one it can answer, then `query`s with `group_by: [product_code, state]` and the range the user gave (default: last closed month).

**Definition.** Profit = average sales price − (CAC + materials + labor + fixed costs allocated + taxes + delivery). Totalled per product and state, `total_profit = revenue − all costs`. Dividing by `units` gives the unit form: `avg_sales_price − unit costs`, with `avg_sales_price = revenue / units`.

| Term | Supplied by | Table and column | Today |
| --- | --- | --- | --- |
| Revenue, units, product | Sales | `sales_order_lines` (`qty`, `unit_price_minor`, `discount_bp`, `line_total_minor`), `products.code`; export `order_lines_v1` | Available |
| State | Shipping, fallback Sales | `shipments.destination_uf`, joined to the order by the text `sales_order_ref`; else `addresses.region` of the shipping address | Available, joined by a text key |
| Taxes | Sales | `sales_order_lines.tax_minor` | Available. Unverified whether `line_total_minor` includes tax; the fact view makes revenue tax-inclusive (adds `tax_minor` if needed) and `tax` is subtracted once. |
| Materials | Inventory, Sales | `stock_movements.unit_cost_minor` (kind `ship`, by `sales_order_line_id`); fallback `bom_lines` × `items.std_cost_minor` | Partly: `std_cost_minor` is nullable, `unit_cost_minor` is optional; products with neither get no materials rows and a warning |
| Delivery | Shipping | `shipments.freight_minor` allocated to lines by revenue share | Available. Freight is per shipment, no weight or volume driver. |
| CAC | Marketing, Sales | `channel_metrics.spend_minor` ÷ new customers in the month, charged to the first order of each new account | Missing: spend is not exported, no link from an account or deal to a campaign |
| Labor | People, Production | hours per work order × hourly rate | Missing |
| Fixed costs | Finance | monthly rent, utilities, depreciation by machine minutes | Missing |

**v1 result.** With the data that exists, v1 can answer `profit_before_labor_fixed_v1` (revenue − tax − materials − CAC − delivery, CAC once spend is exported); `total_profit_v1` stays `draft` and the agent says labor and fixed costs are not captured yet. The metric is named for what it contains so nobody reads it as total profit.

**End to end** (from v2, with `total_profit_v1` certified; v1 is the same with the smaller metric). Month close: finance runs `run_cost_rules('2026-11')` → rows land in `cost_entries` → the agent calls `query_metrics` → Go resolves `total_profit` into two aggregates (sales facts, cost entries) joined on product and state → the SQL runs as the user under RLS → rows plus lineage come back → the agent answers with a table, the range, the definition, and any `no data` warning.

## Gaps

The business hub does not capture these yet; each needs a change in the owning app.

1. **Labor time.** No time entries and no pay rate. Production work orders have no start or end and name the product as free text (`product`), the order as text (`sales_order_ref`). Needs `time_entries` (work order, person or station, minutes) with a `product_id`, a cost rate on `people` visible only to HR and finance, and an export of minutes and payroll cost.
2. **Fixed costs.** No payables or cost ledger. Billing covers receivables only (business-hub gaps #3 and #10). Needs a ledger with category (fixed or variable), period and amount, and a driver (machine minutes from Production).
3. **Marketing attribution.** `channel_metrics` is not exported; `opportunities.source` (inbox, web, referral…) does not match the channel enum (instagram, google, email…); neither opportunities nor accounts carry a campaign; no first-order flag on the account. Needs an export, one shared channel list, `campaign_id` on the opportunity, and the account's first order.
4. **Delivery cost detail.** Freight is per shipment and joined by order number as text. Needs `sales_order_id` on shipments and, if freight should follow weight or volume rather than revenue, item weight.
5. **Clean keys.** Inventory and Billing reference Sales by `uuid` with no foreign key; Production by text. The fact view tolerates this, but mismatches show up as unmatched rows. v1 reports the count of unmatched rows in `coverage`.
6. **Currency and tax semantics.** Single currency (BRL) assumed; whether line totals are gross of tax is unconfirmed.

## Implementation notes (v1)

Where the build differs from the design above:

- **Engine.** `aggregate:` takes an imported export plus `columns:`; the semantic compiler builds `Aggregate` values and reuses `compileAggregate` for all identifier, type and filter validation. Its `noLimit` option drops the per-aggregate limit; the outer query carries `limit + 1` and `collect` marks `truncated`.
- **One aggregate per (model, metric `where`).** Not `filter (where …)` on a shared aggregate: the engine has no filtered aggregates. Sibling measures with the same `where` share one aggregate.
- **Dimension = column.** A dimension's name is its column name (no `column:` or `expr:`), so aggregates join with `USING`. The name `time` is reserved for the bucket.
- **Interfaces.** No new REST routes: `metrics.list`, `metrics.query` and `metrics.explain` are reserved query ids on the existing `POST …/apps/{slug}/queries/{id}` route (a declared id cannot contain a dot), which gives the SDK, the API tokens and the rate limits for free. `query_metrics` (MCP) calls it with `app`. Internal users only.
- **Access.** `requires` is enforced on the metric and on every component metric, before any SQL runs, and `list` omits what the caller may not query.
- **Cost allocation is a Go job, not a SQL function.** `semantic.cost_rules` name a pool metric and a driver metric (not raw sources), so access, RLS and imports come from the metric compiler. `metrics.cost_run` is a reserved action id; it runs as the caller, not `SECURITY DEFINER`, so `cost_entries` has finance-only insert and delete policies instead of none, and the tables are fixed in shape (`cost_entries`, `cost_runs`). Deletes archive rows (soft delete), which keeps the history. No `hook:` variant: an external cron uses a finance user's API token.
- **Cost run controls.** `metrics.cost_run` consumes the workspace's actions-per-minute quota, keeps its own `30/min` rate limit, and writes a `metrics.cost_run` audit event (actor, period, and each rule's run id and entries written; never the pool or driver totals, which the metric's `requires` may gate) after a successful commit.
- **Native schedule.** `schedule: hourly|daily` on a cost rule is run by two jobs of the existing cluster scheduler (`cost_schedule_hourly`, `cost_schedule_daily`; one instance claims each tick). Each tick re-runs the rule for the current month, and for the previous one during its first three days so late data lands; a repeat just replaces the rows (prefer `daily`: every run appends a `cost_runs` row). In cell mode it visits each org. The principal is internal with no user and only the groups required by that rule's pool and driver metrics (and their components); publishing the manifest is the publisher vouching for the job, so an app that must not be able to run it as a group should not declare `schedule:`; it runs `allocateCosts` only (fixed SQL under the app's restricted role), so it can change nothing but the app's `cost_entries` and `cost_runs`, and only where their policies admit those groups. No quota or rate limit applies (the job cadence bounds it); each run is audited with actor `system` (kind `service`). A failed rule is logged and the next tick retries.
- **Cost coverage.** `metrics.query` and `metrics.explain` over a model on `cost_entries`, with a time range, read the latest `cost_runs` row per rule and month (as the caller, so `cost_runs` must be readable by every metric user) and add to `lineage`: `coverage` (`{rule, period, status}` with status `unallocated`, `no_pool` or `no_driver`), `complete` (false when any is listed) and one string per gap in `warnings`. A month with no run at all is `unallocated` (the current month until it is closed); a run whose note says the pool or driver had no data is `no_pool` / `no_driver`. If `cost_runs` cannot be read the warning says coverage could not be checked. It does not compare visible rows with the recorded totals, and a rule is checked for every month whatever `kind` the metric filters. The SDK `<Metric>` shows the warnings under the number.
- **Display format.** A measure (and a metric, which wins; ratio and derived metrics need their own) may declare `format: { type: currency, currency: BRL, minor: 2 }`, `{ type: percent }` or `{ type: number, decimals: 2 }`. Currency values are minor units, percent values fractions. Results stay raw; the format comes back in `metrics.list` and in `lineage.metrics[].format` of `query`/`explain`. `<Metric>` formats with `Intl.NumberFormat` (locale of the browser); `query_metrics` adds `formatted` rows (`BRL 1,234.56`: the ISO code, no symbol tables) for the model to quote.
- **Not built yet:** comparing visible cost rows with the `cost_runs` totals, metric versions and diffs, `owners` as a permission (it is descriptive), `<Chart metric>` and `useMetric`.

## Phased plan

**Prerequisite.** #124 merged.

**v1, smallest useful slice** (target: the question is answered, honestly):

- `semantic:` block parsed and validated at publish (models, simple/ratio/derived metrics, `owners`, `status`, `requires`).
- `query_metrics` (`list`, `query`, `explain`) in MCP and the API, with lineage and coverage.
- A metrics app with `sales_line_facts_v1`, `cost_entries`, `cost_runs` and `run_cost_rules` for the rules that have data: delivery and materials. CAC joins when Marketing exports its spend (the cheapest of the attribution gaps); until then `profit_before_labor_fixed_v1` lacks CAC and says so through coverage. Labor and fixed rules are declared and disabled.
- Metrics: revenue, units, tax, materials, delivery, CAC, `avg_sales_price`, `profit_before_labor_fixed_v1`.
- Out: SDK components, cumulative metrics, multi-hop joins, a native scheduler, OSI export.

**v2:** gaps 1–3 closed in their apps; labor and fixed rules enabled; `total_profit_v1` certified; SDK `<Metric>`, `<Chart metric>`; channel-level CAC.

**v3:** pricing suggestions (below); MetricFlow sidecar only if a real query needs it.

**Pricing suggestions (later).** The layer already gives the inputs: `unit_cost` per product and state (fully loaded), `avg_sales_price`, `margin_pct = total_profit / revenue`. A suggestion is a cost floor and a target margin (`cost / (1 − target)`), compared with the realised price by state. Price history comes from order lines over time (grain month). Elasticity needs volume against price changes, which is a separate model and not part of this layer. Suggestions are returned by an agent query over certified metrics and applied only through an explicit action by a person.

## Later: MetricFlow sidecar

The reason to adopt it: multi-hop entity joins, cumulative metrics, and time spines, which we would otherwise build. It would reuse the same `semantic:` YAML, so a manifest does not change; the generator maps it to a dbt project.

What a spike (scratch only, nothing committed) established:

- Compile needs no database. With a dummy connection profile pointing at a closed port, `dbt parse` and `mf query --explain` produced SQL for a two-model derived metric. The sidecar needs no database credentials and never touches data.
- MetricFlow joins aggregated measures with the same `FULL OUTER JOIN` + `COALESCE` pattern chosen above, so v1 SQL has the same shape and results should match.
- The generated SQL selects from the dbt model's relation. Generated models therefore carry `schema` and `alias` config and a `generate_schema_name` override so the relation resolves to the real export view, never a materialised copy. Nothing is ever `dbt run`.
- A time spine model (day or finer) is required or parsing fails.
- The legacy `semantic_models:` + `measures:` spec compiled. The newer `semantic_model:` under `models:` spec was not tested.
- One CLI call took about 7 s. A service must keep a process warm and use the library; not tested.

Pins (verified on PyPI on 2026-12-07; pin exactly and re-check on upgrade): `metricflow==0.214.0` (Apache-2.0), `dbt-metricflow==0.16.0` (Apache-2.0), `dbt-core==1.12.8` (Apache-2.0), `dbt-postgres==1.11.0`. Python 3.10 to 3.14. Package licenses, including transitive ones, need a review before shipping.

Deployment on a cell: one container beside the Go core, no inbound port from outside the cell, no database credentials, no secrets, read-only filesystem, non-root, resource limits, health check. Go calls it with the semantic manifest (the generated YAML) and the query, and receives SQL plus column metadata. Go validates that the SQL is one `SELECT` over the allowed relations before running it under the caller's RLS. The sidecar image is built in the same pipeline as the core, with an SBOM, and the images stay slim per the repository rules. A sidecar failure degrades `query_metrics` only; apps and queries are unaffected.

## Fallback: if MetricFlow does not fit

v1 does not depend on it, so there is nothing to unwind. If the sidecar is rejected later (licence review of dependencies, operational weight, SQL we cannot validate), we keep the Go compiler and build only what is missing:

| We would lose | We would build |
| --- | --- |
| Multi-hop entity joins | Join planning over declared entities in Go, or flat fact views per model (the v1 workaround) |
| Cumulative and conversion metrics | Window SQL emission; or a materialised running-total column in the cost and fact tables |
| Time spine and gap-filled series | A generated date series, joined left |
| A tested compiler and its spec | Our own tests: golden SQL per metric, and comparison with hand-written SQL on seeded data |
| Interchange with dbt and OSI tools | An exporter, later |

## Risks and open questions

- The allocation job runs with no user. Each exporter must explicitly allow the `hook` kind on its allocation inputs, or the job sees nothing.
- A metric over views owned by several apps depends on their `_v1` columns staying stable; a breaking change surfaces as a publish error in the metrics app, not as wrong numbers.
- Rounding: rows sum exactly to the pool, but a metric at product x state level can differ by a few minor units from a rounded display.
- Both #124 changes were made and verified against the merged code: resolving imported export views, and compiling aggregates without their own `limit`.
