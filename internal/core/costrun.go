package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/flutics/flutics/internal/manifest"
)

// allocate splits pool over weights in proportion, in integer minor units. The
// rows sum exactly to pool: each gets its floor share and the remainder goes
// one unit at a time to the largest fractional parts (ties to the lower index).
// It returns nil when the weights sum to zero or any is negative.
func allocate(pool int64, weights []int64) []int64 {
	bt := new(big.Int)
	for _, w := range weights {
		if w < 0 {
			return nil
		}
		bt.Add(bt, big.NewInt(w))
	}
	if bt.Sign() == 0 || pool < 0 || !bt.IsInt64() {
		return nil
	}
	total := bt.Int64()
	out := make([]int64, len(weights))
	type frac struct {
		i int
		r int64
	}
	fr := make([]frac, len(weights))
	var given int64
	for i, w := range weights {
		num := new(big.Int).Mul(big.NewInt(pool), big.NewInt(w))
		q, r := new(big.Int).QuoRem(num, big.NewInt(total), new(big.Int))
		out[i] = q.Int64()
		given += out[i]
		fr[i] = frac{i, r.Int64()}
	}
	sort.SliceStable(fr, func(a, b int) bool { return fr[a].r > fr[b].r })
	for k := int64(0); k < pool-given; k++ {
		out[fr[k].i]++
	}
	return out
}

// intOf reads a whole number out of a result cell (nil is 0).
func intOf(v any) (int64, error) {
	switch x := v.(type) {
	case nil:
		return 0, nil
	case int64:
		return x, nil
	case int32:
		return int64(x), nil
	case float64:
		if x != math.Trunc(x) || math.Abs(x) >= 1<<63 {
			return 0, fmt.Errorf("%v is not a whole number in range", x)
		}
		return int64(x), nil
	case string:
		r, ok := new(big.Rat).SetString(x)
		if !ok || !r.IsInt() {
			return 0, fmt.Errorf("%q is not a whole number", x)
		}
		return r.Num().Int64(), nil
	case fmt.Stringer:
		return intOf(x.String())
	}
	return 0, fmt.Errorf("unexpected %T", v)
}

// runCostRun is the metrics.cost_run action: for a month (period, a date on
// the 1st) and one rule or all rules, it replaces the rule's cost_entries rows
// with the allocation and records the run in cost_runs, in one transaction.
// It runs as the caller, so the pool and driver metrics follow their requires
// and RLS, and the writes need the app's own insert/delete policies (grant them
// to finance only). A month with no pool or no driver writes no rows and says
// so in cost_runs.note: a gap is visible, never a silent zero.
func (s *Service) runCostRun(ctx context.Context, appID string, args map[string]any, id *Identity) (*Result, error) {
	start := time.Now()
	if id.Kind != "" && id.Kind != "internal" {
		return nil, errf(403, "cost runs are available to internal users only")
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	sem := rt.M.Semantic
	if sem == nil || len(sem.CostRules) == 0 {
		return nil, errf(404, "%s declares no cost rules", rt.Slug)
	}
	aud, err := s.audienceForApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	if err := s.CheckRuntimeAccess(ctx, appID, id.UserID, rt.M, aud, id, "", ""); err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "cr:"+runtimeRateKey(ctx, id, appID, "cost_run"), "30/min"); err != nil {
		return nil, err
	}
	if err := s.enforceActionQuota(ctx, rt, id.UserID); err != nil {
		return nil, err
	}
	var in struct {
		Period string `json:"period"`
		Rule   string `json:"rule"`
	}
	b, _ := json.Marshal(args)
	if err := strictJSON(b, &in); err != nil {
		return nil, errf(400, "bad arguments: %v", err)
	}
	if p, err := time.Parse("2006-01-02", in.Period); err != nil || p.Day() != 1 {
		return nil, errf(400, "period must be the first day of a month (YYYY-MM-01)")
	}
	var rules []*manifest.CostRule
	for _, cr := range sem.CostRules {
		if in.Rule == "" || in.Rule == cr.ID {
			rules = append(rules, cr)
		}
	}
	if len(rules) == 0 {
		return nil, errf(404, "unknown cost rule %q", in.Rule)
	}
	out, err := s.allocateCosts(ctx, rt, id, rules, in.Period)
	if err != nil {
		return nil, err
	}
	s.Usage.Add("actions", 1)
	s.auditCostRun(ctx, rt, id.UserID, "", in.Period, in.Rule, out)
	return &Result{Columns: []string{"rule", "run_id", "pool_minor", "driver_total", "entries", "note"}, Rows: out, Ms: ms(start)}, nil
}

// allocateCosts runs the rules for one month (period, the 1st) in one
// transaction as id, and returns one row per rule.
func (s *Service) allocateCosts(ctx context.Context, rt *appRuntime, id *Identity, rules []*manifest.CostRule, period string) ([]map[string]any, error) {
	appID := rt.AppID
	p, err := time.Parse("2006-01-02", period)
	if err != nil || p.Day() != 1 {
		return nil, errf(400, "period must be the first day of a month (YYYY-MM-01)")
	}
	next := p.AddDate(0, 1, 0).Format("2006-01-02")
	maxRows, maxBytes, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, nil)
	tx, err := s.beginSession(ctx, rt, id, false, timeout)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	tm := &manifest.MetricTime{From: period, To: next, Grain: "month"}
	out := []map[string]any{}
	for _, cr := range rules {
		runID := uuid.NewString()
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1::text, 0))`, appID+"/"+cr.ID+"/"+period); err != nil {
			return nil, err
		}
		read := func(req manifest.MetricRequest) ([]map[string]any, error) {
			req.Limit = min(maxRows, 10000)
			plan, err := manifest.CompileMetrics(rt.M, req, id.Groups)
			if err != nil {
				return nil, errf(400, "rule %s: %v", cr.ID, err)
			}
			rows, err := tx.Query(ctx, plan.SQL, plan.Params...)
			if err != nil {
				return nil, s.importErr(ctx, rt, err)
			}
			res, err := collect(rows, min(maxRows, plan.Limit), maxBytes, false)
			if err != nil {
				return nil, s.importErr(ctx, rt, err)
			}
			if res.Truncated {
				return nil, errf(422, "rule %s: more than %d rows; narrow the driver", cr.ID, maxRows)
			}
			return res.Rows, nil
		}
		poolRows, err := read(manifest.MetricRequest{Metrics: []string{cr.Pool}, Time: tm})
		if err != nil {
			return nil, err
		}
		var pool int64
		if len(poolRows) > 0 {
			if pool, err = intOf(poolRows[0][cr.Pool]); err != nil {
				return nil, errf(422, "rule %s: pool: %v", cr.ID, err)
			}
		}
		drvRows, err := read(manifest.MetricRequest{Metrics: []string{cr.Driver}, GroupBy: cr.By, Time: tm})
		if err != nil {
			return nil, err
		}
		weights := make([]int64, len(drvRows))
		var driverTotal int64
		for i, row := range drvRows {
			if weights[i], err = intOf(row[cr.Driver]); err != nil {
				return nil, errf(422, "rule %s: driver: %v", cr.ID, err)
			}
			driverTotal += weights[i]
		}
		var shares []int64
		note := ""
		if pool < 0 {
			return nil, errf(422, "rule %s: pool is negative (%d); allocate credits by hand", cr.ID, pool)
		}
		if pool == 0 {
			note = "no pool data for " + period
		} else if shares = allocate(pool, weights); shares == nil {
			note = "no driver data for " + period
		}
		if _, err := tx.Exec(ctx, `delete from cost_entries where rule_id = $1 and period = $2::date`, cr.ID, period); err != nil {
			return nil, errf(403, "cost_entries: %v", err)
		}
		var left int
		if err := tx.QueryRow(ctx, `select count(*) from cost_entries where rule_id = $1 and period = $2::date`, cr.ID, period).Scan(&left); err != nil {
			return nil, err
		}
		if left > 0 {
			return nil, errf(409, "rule %s: %d existing rows for %s could not be replaced (the delete policy on cost_entries hides them); nothing was written", cr.ID, left, period)
		}
		written := 0
		cols := append([]string{"period", "kind", "rule_id", "run_id", "amount_minor"}, cr.By...)
		ins := insertSQLFor(rt.M.Table("cost_entries"), cols)
		for i, row := range drvRows {
			if shares == nil || shares[i] == 0 {
				continue
			}
			vals := []any{period, cr.Kind, cr.ID, runID, shares[i]}
			for _, d := range cr.By {
				if row[d] == nil {
					return nil, errf(422, "rule %s: the driver has a group with no %s; fix the data", cr.ID, d)
				}
				vals = append(vals, row[d])
			}
			if _, err := tx.Exec(ctx, ins, vals...); err != nil {
				return nil, errf(403, "cost_entries: %v", err)
			}
			written++
		}
		if _, err := tx.Exec(ctx, insertSQLFor(rt.M.Table("cost_runs"), []string{"run_id", "rule_id", "period", "pool_minor", "driver_total", "entries", "note"}),
			runID, cr.ID, period, pool, driverTotal, written, note); err != nil {
			return nil, errf(403, "cost_runs: %v", err)
		}
		out = append(out, map[string]any{"rule": cr.ID, "run_id": runID, "pool_minor": pool, "driver_total": driverTotal, "entries": written, "note": note})
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return out, nil
}

func quoteAll(cols []string) string {
	q := make([]string, len(cols))
	for i, c := range cols {
		q[i] = manifest.QuoteIdent(c)
	}
	return strings.Join(q, ", ")
}

// insertSQLFor renders an insert of one row, each parameter cast to its column's type.
func insertSQLFor(t *manifest.Table, cols []string) string {
	vals := make([]string, len(cols))
	for i, c := range cols {
		typ := "text"
		if col := t.Column(c); col != nil {
			typ, _ = manifest.PGType(col.Type)
		}
		vals[i] = fmt.Sprintf("($%d::text)::%s", i+1, typ)
	}
	return "insert into " + manifest.QuoteIdent(t.Name) + " (" + quoteAll(cols) + ") values (" + strings.Join(vals, ", ") + ")"
}

// auditCostRun records a run. Ids and counts only: pool and driver totals can
// be gated by requires/RLS, and the audit log is not.
func (s *Service) auditCostRun(ctx context.Context, rt *appRuntime, actorID, actor, period, rule string, out []map[string]any) {
	runs := make([]map[string]any, len(out))
	for i, o := range out {
		runs[i] = map[string]any{"rule": o["rule"], "run_id": o["run_id"], "entries": o["entries"]}
	}
	s.Audit(ctx, rt.WorkspaceID, actorID, actor, "metrics.cost_run", rt.Slug+".cost_run:"+period, map[string]any{"period": period, "rule": rule, "runs": runs})
}
