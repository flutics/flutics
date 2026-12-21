package core

import (
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

func TestScheduleAdminDisableRepublishAndRunNow(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	slug := "sched-t"
	now := time.Now().UTC()
	must(t, f.s.runSchedules(ctx, now.Add(2*time.Hour)))
	var lastRun time.Time
	must(t, f.s.DB.QueryRow(ctx, `select last_run_at from flutics.app_schedules where app_id = $1 and name = 'ok_job'`, res.App.ID).Scan(&lastRun))

	must(t, f.s.SetAppSchedule(ctx, f.wsA.ID, slug, "ok_job", false, f.owner.ID))
	must(t, f.s.runSchedules(ctx, now.Add(3*time.Hour)))
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.pings`).Scan(&n))
	if n != 1 {
		t.Fatalf("disabled schedule fired: pings=%d", n)
	}

	_, err = f.publish(t, f.wsA, f.owner, strings.Replace(scheduleApp, "    args: { note: hi }", "    args: { note: hi2 }", 1))
	must(t, err)
	var lastAfter time.Time
	var enabled bool
	must(t, f.s.DB.QueryRow(ctx, `select last_run_at, enabled from flutics.app_schedules where app_id = $1 and name = 'ok_job'`, res.App.ID).Scan(&lastAfter, &enabled))
	if !lastRun.Equal(lastAfter) || enabled {
		t.Fatalf("republish reset state: last=%v after=%v enabled=%v", lastRun, lastAfter, enabled)
	}

	list, err := f.s.ListAppSchedules(ctx, f.wsA.ID, slug)
	must(t, err)
	if len(list) != 2 || list[0].Action != "ping" {
		t.Fatalf("list: %+v", list)
	}

	sch, err := f.s.RunAppScheduleNow(ctx, f.wsA.ID, slug, "ok_job", f.owner.ID)
	must(t, err)
	if sch.LastStatus != "ok" {
		t.Fatalf("run now: %+v", sch)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'schedule.run' and workspace_id = $1`, f.wsA.ID).Scan(&n))
	if n < 2 {
		t.Fatalf("audit schedule.run: %d", n)
	}

	var audits int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'schedule.disable' and workspace_id = $1`, f.wsA.ID).Scan(&audits))
	if audits != 1 {
		t.Fatalf("disable audit: %d", audits)
	}
}

func TestScheduleRunNowWhileRunningRejected(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	now := time.Now().UTC()
	_, err = f.s.DB.Exec(ctx, `update flutics.app_schedules set last_status = 'running', last_run_at = $1 where name = 'ok_job'`, now)
	must(t, err)
	_, err = f.s.RunAppScheduleNow(ctx, f.wsA.ID, "sched-t", "ok_job", f.owner.ID)
	if st := status(err); st != 409 {
		t.Fatalf("running conflict: %d", st)
	}
}

func TestScheduledRunServiceAudit(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	must(t, f.s.runSchedules(ctx, time.Now().UTC().Add(2*time.Hour)))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'schedule.run' and workspace_id = $1 and actor_kind = 'service'`, f.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatalf("service audit: %d", n)
	}
	var dur int
	must(t, f.s.DB.QueryRow(ctx, `select last_duration_ms from flutics.app_schedules where name = 'ok_job'`).Scan(&dur))
	if dur < 0 {
		t.Fatalf("duration: %d", dur)
	}
}

func TestScheduleAdminUnknownApp(t *testing.T) {
	f := setup(t)
	if err := f.s.SetAppSchedule(ctx, f.wsA.ID, "nope", "x", false, f.owner.ID); err != ErrNotFound {
		t.Fatalf("app: %v", err)
	}
}

func TestScheduleRunNowNeedsTheScheduleGroups(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	if _, err := f.s.RunAppScheduleNow(ctx, f.wsA.ID, "sched-t", "ok_job", f.alice.ID); status(err) != 403 {
		t.Fatalf("a member without the group ran a schedule with it: %v", err)
	}
}

func TestTickSkipsAScheduleRunningManually(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	last := time.Now().UTC().Add(-90 * time.Second) // due, yet inside the run lease
	_, err = f.s.DB.Exec(ctx, `update flutics.app_schedules set last_status = 'running', last_run_at = $1 where name = 'ok_job'`, last)
	must(t, err)
	must(t, f.s.runSchedules(ctx, time.Now().UTC()))
	var st string
	must(t, f.s.DB.QueryRow(ctx, `select last_status from flutics.app_schedules where name = 'ok_job'`).Scan(&st))
	if st != "running" {
		t.Fatalf("tick claimed a schedule that is running: %s", st)
	}
}
