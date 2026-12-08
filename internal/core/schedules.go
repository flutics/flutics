package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

// scheduleTimeout bounds one run, like a delivery.
const scheduleTimeout = 5 * time.Minute

// syncSchedules records a published manifest's schedules and drops removed
// ones. A changed spec keeps its last run, so a republish does not fire early.
// Running with groups is a privilege, so the publisher must hold them.
func (s *Service) syncSchedules(ctx context.Context, tx pgx.Tx, orgID any, wsID, appID string, m *manifest.Manifest, actorID string, perms rbac.Set) error {
	var held []string
	names := []string{}
	for _, sc := range m.Schedules {
		if err := s.requireGroups(ctx, perms, actorID, wsID, &held, "schedule "+sc.Name, sc.Groups); err != nil {
			return err
		}
		spec, err := json.Marshal(sc)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into flutics.app_schedules(app_id, org_id, name, spec) values ($1,$2,$3,$4)
			on conflict (app_id, name) do update set spec = excluded.spec`, appID, orgID, sc.Name, spec); err != nil {
			return err
		}
		names = append(names, sc.Name)
	}
	_, err := tx.Exec(ctx, `delete from flutics.app_schedules where app_id = $1 and not (name = any($2::text[]))`, appID, names)
	return err
}

// SchedulesJob is the cluster job (one tick a minute) that fires due schedules.
func (s *Service) SchedulesJob(ctx context.Context) error {
	return s.runSchedules(ctx, time.Now().UTC())
}

// runSchedules fires every due schedule once. A run is claimed by moving
// last_run_at from the value just read to now, so concurrent runners fire it
// once, and the time a server was down is skipped, not made up.
// shortcut: schedules run one after another in the tick that finds them; a slow
// job delays the others, so give each its own worker if that happens.
func (s *Service) runSchedules(ctx context.Context, now time.Time) error {
	ctx = WithRequestMeta(org.WithSystem(ctx), RequestMeta{ActorKind: "service"})
	return s.eachOrg(ctx, func(ctx context.Context) error {
		rows, err := s.DB.Query(ctx, `select app_id, name, spec, last_run_at from flutics.app_schedules`)
		if err != nil {
			return err
		}
		type job struct {
			appID, name string
			spec        []byte
			last        time.Time
		}
		jobs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (j job, err error) {
			err = r.Scan(&j.appID, &j.name, &j.spec, &j.last)
			return
		})
		if err != nil {
			return err
		}
		for _, j := range jobs {
			var sc manifest.Schedule
			if err := json.Unmarshal(j.spec, &sc); err != nil || !sc.Due(j.last, now) {
				continue
			}
			tag, err := s.DB.Exec(ctx, `update flutics.app_schedules set last_run_at = $3, last_status = 'running', last_error = ''
				where app_id = $1 and name = $2 and last_run_at = $4`, j.appID, j.name, now, j.last)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				continue // another runner fired it
			}
			runErr := s.runSchedule(ctx, j.appID, &sc)
			status, msg := "ok", ""
			var qe *Error
			if errors.As(runErr, &qe) && qe.Code == "rate_limited" {
				// Over the workspace action quota: skip this run; the next one is due on schedule.
				status, msg, runErr = "skipped", runErr.Error(), nil
				slog.WarnContext(ctx, "schedule skipped over quota", "app_id", j.appID, "schedule", sc.Name, "err", msg)
			} else if runErr != nil {
				status, msg = "error", runErr.Error()
				slog.WarnContext(ctx, "schedule failed", "app_id", j.appID, "schedule", sc.Name, "err", runErr)
			}
			metrics.ObserveJob("app_schedule", runErr)
			if len(msg) > 1000 {
				msg = strings.ToValidUTF8(msg[:1000], "")
			}
			// Record the outcome even when the server is shutting down.
			if _, err := s.DB.Exec(context.WithoutCancel(ctx), `update flutics.app_schedules set last_status = $3, last_error = $4
				where app_id = $1 and name = $2 and last_run_at = $5`, j.appID, j.name, status, msg, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// runSchedule runs the action as a service identity with no user and exactly
// the schedule's groups, under the app's own restricted role like any action.
func (s *Service) runSchedule(ctx context.Context, appID string, sc *manifest.Schedule) error {
	ctx, cancel := context.WithTimeout(ctx, scheduleTimeout)
	defer cancel()
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	a := rt.M.Action(sc.Action)
	if a == nil {
		return fmt.Errorf("%s no longer declares the action %q", rt.Slug, sc.Action)
	}
	if err := s.enforceActionQuota(ctx, rt, ""); err != nil {
		return err
	}
	id := &Identity{Email: "system:schedule", Name: "schedule " + sc.Name, Kind: "internal", Groups: lowerAll(sc.Groups)}
	if a.Kind == "transaction" {
		_, err = s.execTransaction(ctx, rt, a, sc.Args, id, s.actionEvent(rt, rt, a, id), "")
	} else {
		_, err = s.execAction(ctx, rt, a, sc.Args, id, s.actionEvent(rt, rt, a, id), rt.AppID)
	}
	return err
}
