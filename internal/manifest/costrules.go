package manifest

import "fmt"

// CostRule allocates the pool metric's total for a month over the driver
// metric's shares per By dimension and writes the result as cost_entries rows.
// Both are ordinary metrics, so access (requires), RLS and imports behave as
// they do for any metric query.
type CostRule struct {
	ID     string   `json:"id" yaml:"id"`
	Kind   string   `json:"kind" yaml:"kind"`
	Pool   string   `json:"pool" yaml:"pool"`
	Driver string   `json:"driver" yaml:"driver"`
	By     []string `json:"by" yaml:"by"`
	// Schedule runs the rule natively for the current and previous month:
	// "hourly" or "daily" (empty: only on demand).
	Schedule string `json:"schedule,omitempty" yaml:"schedule"`
}

// The tables a cost rule writes; their columns are fixed so the job needs no
// per-app mapping. By dimensions are extra cost_entries columns.
var (
	costEntryCols = map[string]string{"period": "date", "kind": "text", "rule_id": "text", "run_id": "text", "amount_minor": "bigint"}
	costRunCols   = map[string]string{"run_id": "text", "rule_id": "text", "period": "date", "pool_minor": "bigint", "driver_total": "bigint", "entries": "int", "note": "text"}
)

func validateCostRules(r *Result, m *Manifest) {
	s := m.Semantic
	if s == nil || len(s.CostRules) == 0 {
		return
	}
	need := func(table string, cols map[string]string) *Table {
		t := m.Table(table)
		if t == nil {
			r.err("semantic.cost_rules", "table %q is required", table)
			return nil
		}
		for n, ty := range cols {
			c := t.Column(n)
			if c == nil {
				r.err("semantic.cost_rules", "table %q needs column %q (%s)", table, n, ty)
			} else if a, _ := PGType(c.Type); a != mustPG(ty) {
				r.err("semantic.cost_rules", "table %q column %q must be %s", table, n, ty)
			}
		}
		return t
	}
	entries := need("cost_entries", costEntryCols)
	need("cost_runs", costRunCols)
	// A probe compiles as a caller holding every group a metric needs, so
	// only structural problems surface.
	var all []string
	for _, mt := range s.Metrics {
		all = append(all, mt.Requires...)
	}
	probe := &MetricTime{From: "2026-01-01", To: "2026-02-01", Grain: "month"}
	seen := map[string]bool{}
	for i, cr := range s.CostRules {
		p := fmt.Sprintf("semantic.cost_rules[%d]", i)
		switch {
		case !identRe.MatchString(cr.ID):
			r.err(p+".id", "must be a lowercase identifier")
		case seen[cr.ID]:
			r.err(p+".id", "duplicate rule %q", cr.ID)
		}
		seen[cr.ID] = true
		if cr.Schedule != "" && cr.Schedule != "hourly" && cr.Schedule != "daily" {
			r.err(p+".schedule", "must be hourly or daily")
		}
		if cr.Kind == "" {
			r.err(p+".kind", "is required")
		}
		if len(cr.By) == 0 {
			r.err(p+".by", "at least one dimension is required")
		}
		for _, d := range cr.By {
			if entries != nil && costEntryCols[d] == "" && entries.Column(d) == nil {
				r.err(p+".by", "cost_entries has no column %q", d)
			}
			if costEntryCols[d] != "" {
				r.err(p+".by", "%q is a reserved cost_entries column", d)
			}
		}
		for _, side := range []struct {
			name, metric string
			by           []string
		}{{"pool", cr.Pool, nil}, {"driver", cr.Driver, cr.By}} {
			if s.metric(side.metric) == nil {
				r.err(p+"."+side.name, "unknown metric %q", side.metric)
				continue
			}
			if _, err := CompileMetrics(m, MetricRequest{Metrics: []string{side.metric}, GroupBy: side.by, Time: probe}, all); err != nil {
				r.err(p+"."+side.name, "%v", err)
			}
		}
	}
}

// RequiredGroups returns the groups the named metrics (and the metrics they
// are built from) require.
func (s *Semantic) RequiredGroups(names ...string) []string {
	var out []string
	for _, n := range names {
		mt := s.metric(n)
		if mt == nil {
			continue
		}
		var leaves []*SemMetric
		s.leaves(n, map[string]bool{}, &leaves)
		for _, x := range append([]*SemMetric{mt}, leaves...) {
			out = append(out, x.Requires...)
		}
	}
	return out
}

// ModelTable returns the table (or imported view) a semantic model reads.
func (s *Semantic) ModelTable(name string) string {
	for _, m := range s.Models {
		if m.Name == name {
			return m.Table
		}
	}
	return ""
}
