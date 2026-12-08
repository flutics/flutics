package core

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

const scheduleApp = `
manifest: 1
name: Sched
slug: sched-t
tables:
  pings:
    columns:
      note: { type: text, required: true }
    rls: { select: "true", insert: "flutics_rt.has_group('finance')" }
actions:
  - id: ping
    kind: insert_data
    table: pings
    args: { note: {} }
schedules:
  - name: ok_job
    every: 1m
    groups: [finance]
    action: ping
    args: { note: hi }
  - name: denied_job
    cron: "*/5 * * * *"
    action: ping
    args: { note: nope }
`

func TestSchedulesFireOnceRecordOutcomeAndSkipMissedRuns(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, scheduleApp)
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	pings := func() (n int) {
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.pings`).Scan(&n))
		return
	}
	state := func(name string) (status, errMsg string) {
		must(t, f.s.DB.QueryRow(ctx, `select last_status, last_error from flutics.app_schedules where name = $1`, name).Scan(&status, &errMsg))
		return
	}
	// Publishing starts the clock: nothing is due yet.
	now := time.Now().UTC()
	must(t, f.s.runSchedules(ctx, now))
	if n := pings(); n != 0 {
		t.Fatalf("fired before due: %d", n)
	}
	// Ten days later, two runners race: the job fires once, not 14400 times.
	later := now.Add(240 * time.Hour)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			must(t, f.s.runSchedules(ctx, later))
		}()
	}
	wg.Wait()
	if n := pings(); n != 1 {
		t.Fatalf("pings after two runners and a long gap = %d, want 1", n)
	}
	if st, e := state("ok_job"); st != "ok" || e != "" {
		t.Fatalf("ok_job %q %q", st, e)
	}
	// The job without the group is denied by RLS; the failure is recorded.
	if st, e := state("denied_job"); st != "error" || e == "" {
		t.Fatalf("denied_job %q %q", st, e)
	}
	must(t, f.s.runSchedules(ctx, later.Add(30*time.Second)))
	if n := pings(); n != 1 {
		t.Fatalf("fired again before the interval: %d", n)
	}
	must(t, f.s.runSchedules(ctx, later.Add(time.Minute)))
	if n := pings(); n != 2 {
		t.Fatalf("pings after the interval = %d, want 2", n)
	}
	// Republishing without schedules removes them.
	_, err = f.publish(t, f.wsA, f.owner, scheduleApp[:strings.Index(scheduleApp, "schedules:")])
	must(t, err)
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.app_schedules`).Scan(&n))
	if n != 0 {
		t.Fatalf("schedules left after removal: %d", n)
	}
}

func TestScheduleGroupsNeedAPublisherWhoHoldsThem(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.alice, scheduleApp)
	if status(err) != 403 {
		t.Fatalf("a member without the group published a schedule that runs with it: %v", err)
	}
}

func TestScheduleOverActionQuotaIsSkipped(t *testing.T) {
	f := setup(t)
	// Both jobs hold the group, so which one the quota admits does not matter.
	res, err := f.publish(t, f.wsA, f.owner, strings.Replace(scheduleApp, "    action: ping\n    args: { note: nope }", "    groups: [finance]\n    action: ping\n    args: { note: nope }", 1))
	must(t, err)
	rt, err := f.s.runtimeFor(ctx, res.App.ID)
	must(t, err)
	// The quota window is the wall-clock minute; do not straddle a boundary.
	if sec := time.Now().Second(); sec >= 56 {
		time.Sleep(time.Duration(61-sec) * time.Second)
	}
	mustSetQuota(t, f.s, "workspace", f.wsA.ID, QuotaActionsPerMinute, 1)
	// Two schedules are due; the quota admits one, the other is skipped, not failed.
	must(t, f.s.runSchedules(ctx, time.Now().UTC().Add(240*time.Hour)))
	var skipped, pings int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.app_schedules where last_status = 'skipped'`).Scan(&skipped))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from `+manifest.QuoteIdent(rt.Schema)+`.pings`).Scan(&pings))
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1", skipped)
	}
	if pings != 1 {
		t.Fatalf("pings = %d, quota admits exactly 1", pings)
	}
}
