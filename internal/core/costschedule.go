package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
)

// CostScheduleJob runs every cost rule whose manifest says schedule: every
// ("hourly" or "daily") for the current and the previous month, so late data
// is picked up. The cluster scheduler spaces the runs and ensures one instance
// runs each tick; a run replaces its rows, so a repeat is harmless.
//
// The principal is scoped by construction, not by a role: it is an internal
// identity with no user and only the groups the app's metrics require, and the
// job executes nothing but allocateCosts' fixed statements under the app's
// restricted role, so the only rows it can change are the app's cost_entries and
// cost_runs (its insert/delete policies must admit those groups, as for a person).
func (s *Service) CostScheduleJob(every string) func(context.Context) error {
	return func(ctx context.Context) error {
		return s.runCostSchedule(ctx, every, time.Now().UTC())
	}
}

func (s *Service) runCostSchedule(ctx context.Context, every string, now time.Time) error {
	ctx = org.WithSystem(ctx)
	rows, err := s.DB.Query(ctx, `select a.id, a.org_id from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id
		where jsonb_path_exists(v.manifest, '$.semantic.cost_rules[*] ? (@.schedule == $s)', jsonb_build_object('s', $1::text))`, every)
	if err != nil {
		return err
	}
	type app struct{ id, org string }
	var apps []app
	for rows.Next() {
		var a app
		if err := rows.Scan(&a.id, &a.org); err != nil {
			rows.Close()
			return err
		}
		apps = append(apps, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	periods := []string{month.AddDate(0, -1, 0).Format("2006-01-02"), month.Format("2006-01-02")}
	for _, a := range apps {
		actx := ctx
		if oid, err := org.ParseID(a.org); err == nil {
			actx = org.WithContext(ctx, oid)
		}
		rt, err := s.runtimeFor(actx, a.id)
		if err != nil {
			slog.WarnContext(ctx, "cost schedule: app skipped", "app_id", a.id, "err", err)
			continue
		}
		var rules []*manifest.CostRule
		var groups []string
		for _, cr := range rt.M.Semantic.CostRules {
			if cr.Schedule == every {
				rules = append(rules, cr)
			}
		}
		for _, mt := range rt.M.Semantic.Metrics {
			groups = append(groups, mt.Requires...)
		}
		id := &Identity{Email: "system:cost-schedule", Name: "cost schedule", Kind: "internal", Groups: groups}
		for _, period := range periods {
			out, err := s.allocateCosts(actx, rt, id, rules, period)
			if err != nil {
				slog.WarnContext(ctx, "cost schedule: run failed", "app", rt.Slug, "period", period, "err", err)
				continue
			}
			s.auditCostRun(actx, rt, "", "system", period, "", out)
		}
	}
	return nil
}
