package core

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/org"
)

// CostScheduleJob runs every cost rule whose manifest says schedule: every
// ("hourly" or "daily") for the current month, and the previous one during
// its first three days so late data is picked up. The cluster scheduler spaces the runs and ensures one instance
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
	// Forced RLS hides every app from a context without an org (cell mode), so visit each org.
	ctx = WithRequestMeta(org.WithSystem(ctx), RequestMeta{ActorKind: "service"})
	return s.eachOrg(ctx, func(ctx context.Context) error {
		rows, err := s.DB.Query(ctx, `select a.id from flutics.apps a join flutics.app_versions v on v.id = a.current_version_id
			where jsonb_path_exists(v.manifest, '$.semantic.cost_rules[*] ? (@.schedule == $s)', jsonb_build_object('s', $1::text))`, every)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		// The previous month only while late data is still arriving.
		month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		periods := []string{month.Format("2006-01-02")}
		if now.Day() <= 3 {
			periods = append([]string{month.AddDate(0, -1, 0).Format("2006-01-02")}, periods...)
		}
		for _, appID := range ids {
			rt, err := s.runtimeFor(ctx, appID)
			if err != nil || rt.M.Semantic == nil {
				slog.WarnContext(ctx, "cost schedule: app skipped", "app_id", appID, "err", err)
				continue
			}
			var rules []*manifest.CostRule
			var groups []string
			for _, cr := range rt.M.Semantic.CostRules {
				if cr.Schedule == every {
					rules = append(rules, cr)
					groups = append(groups, rt.M.Semantic.RequiredGroups(cr.Pool, cr.Driver)...)
				}
			}
			id := &Identity{Email: "system:cost-schedule", Name: "cost schedule", Kind: "internal", Groups: groups}
			for _, period := range periods {
				out, err := s.allocateCosts(ctx, rt, id, rules, period)
				if err != nil {
					slog.WarnContext(ctx, "cost schedule: run failed", "app", rt.Slug, "period", period, "err", err)
					continue
				}
				s.auditCostRun(ctx, rt, "", "system", period, "", out)
			}
		}
		return nil
	})
}
