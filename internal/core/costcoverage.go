package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

// maxCoverageMonths bounds the cost_runs lookup for a very wide range.
const maxCoverageMonths = 36

// addCostCoverage adds to plan.Lineage (as the caller, so RLS applies) a
// warning for each month of the range that a cost rule has not allocated, or
// allocated nothing because the pool or the driver had no data. It applies
// only to a ranged query over the cost_entries table, and a failure to check
// is itself a warning: the numbers must not look complete when we do not know.
func (s *Service) addCostCoverage(ctx context.Context, rt *appRuntime, id *Identity, plan *manifest.MetricPlan) {
	sem := rt.M.Semantic
	if sem == nil || len(sem.CostRules) == 0 {
		return
	}
	models, _ := plan.Lineage["models"].([]string)
	touches := false
	for _, n := range models {
		if sem.ModelTable(n) == "cost_entries" {
			touches = true
		}
	}
	rng, _ := plan.Lineage["range"].(map[string]any)
	if !touches || rng == nil {
		return
	}
	from, e1 := time.Parse("2006-01-02", fmt.Sprint(rng["from"]))
	to, e2 := time.Parse("2006-01-02", fmt.Sprint(rng["to"]))
	if e1 != nil || e2 != nil {
		return
	}
	var months []string
	for m := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC); m.Before(to) && len(months) < maxCoverageMonths; m = m.AddDate(0, 1, 0) {
		months = append(months, m.Format("2006-01-02"))
	}
	if len(months) == 0 {
		return
	}
	truncated := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, len(months), 0).Before(to)
	cov := []map[string]any{}
	warn := func(rule, period, status, msg string) {
		cov = append(cov, map[string]any{"rule": rule, "period": period, "status": status})
		plan.Lineage["warnings"] = append(asStrings(plan.Lineage["warnings"]), fmt.Sprintf("cost rule %q, %s: %s", rule, period[:7], msg))
	}
	last, err := s.latestCostRuns(ctx, rt, id, months[0], months[len(months)-1])
	if err != nil {
		plan.Lineage["warnings"] = append(asStrings(plan.Lineage["warnings"]), "cost coverage could not be checked; costs may be incomplete")
		plan.Lineage["complete"] = false
		return
	}
	for _, cr := range sem.CostRules {
		for _, p := range months {
			note, ok := last[cr.ID+"|"+p]
			switch {
			case !ok:
				warn(cr.ID, p, "unallocated", "unallocated (no cost run)")
			case strings.Contains(note, "no pool data"):
				warn(cr.ID, p, "no_pool", "nothing allocated, the pool has no data")
			case strings.Contains(note, "no driver data"):
				warn(cr.ID, p, "no_driver", "nothing allocated, the driver has no data (missing drivers)")
			}
		}
	}
	plan.Lineage["coverage"] = cov
	if truncated {
		plan.Lineage["warnings"] = append(asStrings(plan.Lineage["warnings"]), fmt.Sprintf("cost coverage checked only the first %d months of the range", maxCoverageMonths))
	}
	plan.Lineage["complete"] = len(cov) == 0 && !truncated
}

func asStrings(v any) []string {
	out, _ := v.([]string)
	return out
}

// latestCostRuns maps "rule|period" to the note of that month's latest run.
func (s *Service) latestCostRuns(ctx context.Context, rt *appRuntime, id *Identity, first, last string) (map[string]string, error) {
	_, _, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, nil)
	tx, err := s.beginSession(ctx, rt, id, true, timeout)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `select distinct on (rule_id, period) rule_id, to_char(period, 'YYYY-MM-DD'), coalesce(note, '') from cost_runs
		where deleted_at is null and period >= $1::date and period <= $2::date order by rule_id, period, created_at desc`, first, last)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var r, p, n string
		if err := rows.Scan(&r, &p, &n); err != nil {
			return nil, err
		}
		out[r+"|"+p] = n
	}
	return out, rows.Err()
}
