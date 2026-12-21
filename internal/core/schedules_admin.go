package core

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/rbac"
)

// AppSchedule is an admin view of one manifest schedule row (no args).
type AppSchedule struct {
	Name           string    `json:"name"`
	Cron           string    `json:"cron,omitempty"`
	Every          string    `json:"every,omitempty"`
	Action         string    `json:"action"`
	Enabled        bool      `json:"enabled"`
	LastRunAt      time.Time `json:"last_run_at"`
	LastStatus     string    `json:"last_status"`
	LastError      string    `json:"last_error"`
	LastDurationMs int       `json:"last_duration_ms"`
}

func (s *Service) ListAppSchedules(ctx context.Context, wsID, appSlug string) ([]AppSchedule, error) {
	app, err := s.appBySlugInWorkspace(ctx, WorkspaceID(wsID), AppSlug(appSlug))
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `select name, spec, enabled, last_run_at, last_status, last_error, last_duration_ms
		from flutics.app_schedules where app_id = $1 order by name`, app.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppSchedule
	for rows.Next() {
		var name string
		var spec []byte
		var sch AppSchedule
		if err := rows.Scan(&name, &spec, &sch.Enabled, &sch.LastRunAt, &sch.LastStatus, &sch.LastError, &sch.LastDurationMs); err != nil {
			return nil, err
		}
		var sc manifest.Schedule
		if err := json.Unmarshal(spec, &sc); err != nil {
			return nil, err
		}
		sch.Name = name
		sch.Cron = sc.Cron
		sch.Every = sc.Every
		sch.Action = sc.Action
		out = append(out, sch)
	}
	return out, rows.Err()
}

func (s *Service) SetAppSchedule(ctx context.Context, wsID, appSlug, name string, enabled bool, actorID string) error {
	app, err := s.appBySlugInWorkspace(ctx, WorkspaceID(wsID), AppSlug(appSlug))
	if err != nil {
		return err
	}
	tag, err := s.DB.Exec(ctx, `update flutics.app_schedules set enabled = $3 where app_id = $1 and name = $2`, app.ID, name, enabled)
	if err != nil {
		return mapPgErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	action := "schedule.disable"
	if enabled {
		action = "schedule.enable"
	}
	s.Audit(ctx, wsID, actorID, "", action, appSlug+".schedule:"+name, nil)
	return nil
}

// RunAppScheduleNow fires one schedule synchronously. Manual runs are allowed when disabled.
func (s *Service) RunAppScheduleNow(ctx context.Context, wsID, appSlug, name, actorID string) (AppSchedule, error) {
	app, err := s.appBySlugInWorkspace(ctx, WorkspaceID(wsID), AppSlug(appSlug))
	if err != nil {
		return AppSchedule{}, err
	}
	var spec []byte
	var lastRun time.Time
	var lastStatus string
	err = s.DB.QueryRow(ctx, `select spec, last_run_at, last_status from flutics.app_schedules where app_id = $1 and name = $2`,
		app.ID, name).Scan(&spec, &lastRun, &lastStatus)
	if noRows(err) {
		return AppSchedule{}, ErrNotFound
	}
	if err != nil {
		return AppSchedule{}, mapPgErr(err)
	}
	var sc manifest.Schedule
	if err := json.Unmarshal(spec, &sc); err != nil {
		return AppSchedule{}, err
	}
	// The run executes with the schedule's groups, so the caller must hold them, as the publisher did.
	perms, err := rbac.Effective(ctx, s.DB, actorID, wsID)
	if err != nil {
		return AppSchedule{}, err
	}
	if err := s.requireGroups(ctx, perms, actorID, wsID, new([]string), "schedule "+name, sc.Groups); err != nil {
		return AppSchedule{}, err
	}
	now := time.Now().UTC()
	if lastStatus == "running" && now.Sub(lastRun) < scheduleTimeout {
		return AppSchedule{}, errf(409, "schedule is already running")
	}
	tag, err := s.DB.Exec(ctx, `update flutics.app_schedules set last_run_at = $3, last_status = 'running', last_error = ''
		where app_id = $1 and name = $2 and last_run_at = $4`, app.ID, name, now, lastRun)
	if err != nil {
		return AppSchedule{}, mapPgErr(err)
	}
	if tag.RowsAffected() != 1 {
		return AppSchedule{}, errf(409, "schedule is already running")
	}
	start := time.Now()
	runErr := s.runSchedule(ctx, app.ID, &sc)
	if err := s.recordScheduleOutcome(ctx, app.ID, name, now, start, runErr, actorID, ""); err != nil {
		return AppSchedule{}, err
	}
	return s.appScheduleByName(ctx, app.ID, name)
}

func (s *Service) appScheduleByName(ctx context.Context, appID, name string) (AppSchedule, error) {
	var spec []byte
	var sch AppSchedule
	err := s.DB.QueryRow(ctx, `select spec, enabled, last_run_at, last_status, last_error, last_duration_ms
		from flutics.app_schedules where app_id = $1 and name = $2`, appID, name).Scan(
		&spec, &sch.Enabled, &sch.LastRunAt, &sch.LastStatus, &sch.LastError, &sch.LastDurationMs)
	if noRows(err) {
		return AppSchedule{}, ErrNotFound
	}
	if err != nil {
		return AppSchedule{}, err
	}
	var sc manifest.Schedule
	if err := json.Unmarshal(spec, &sc); err != nil {
		return AppSchedule{}, err
	}
	sch.Name = name
	sch.Cron = sc.Cron
	sch.Every = sc.Every
	sch.Action = sc.Action
	return sch, nil
}

func scheduleRunStatus(runErr error) (status, msg string) {
	status, msg = "ok", ""
	var qe *Error
	if errors.As(runErr, &qe) && qe.Code == "rate_limited" {
		return "skipped", runErr.Error()
	}
	if runErr != nil {
		return "error", runErr.Error()
	}
	return status, msg
}

func (s *Service) recordScheduleOutcome(ctx context.Context, appID, name string, claimTime, start time.Time, runErr error, auditActorID, auditActor string) error {
	status, msg := scheduleRunStatus(runErr)
	if status == "skipped" {
		slog.WarnContext(ctx, "schedule skipped over quota", "app_id", appID, "schedule", name, "err", msg)
		runErr = nil
	} else if runErr != nil {
		slog.WarnContext(ctx, "schedule failed", "app_id", appID, "schedule", name, "err", runErr)
	}
	metrics.ObserveJob("app_schedule", runErr)
	if len(msg) > 1000 {
		msg = strings.ToValidUTF8(msg[:1000], "")
	}
	durationMs := int(time.Since(start).Milliseconds())
	tag, err := s.DB.Exec(context.WithoutCancel(ctx), `update flutics.app_schedules set last_status = $3, last_error = $4, last_duration_ms = $5
		where app_id = $1 and name = $2 and last_run_at = $6`, appID, name, status, msg, durationMs, claimTime)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return nil // the row was republished or removed meanwhile; nothing to record
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil // outcome recorded; audit best-effort
	}
	target := rt.Slug + ".schedule:" + name
	meta := map[string]any{"status": status}
	if msg != "" {
		meta["error"] = msg
	}
	meta["duration_ms"] = durationMs
	s.Audit(ctx, rt.WorkspaceID, auditActorID, auditActor, "schedule.run", target, meta)
	return nil
}
