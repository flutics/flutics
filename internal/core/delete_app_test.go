package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/events"
)

const deleteGuardWarehouse = `
manifest: 1
name: Warehouse
slug: warehouse
tables:
  items:
    columns:
      title: { type: text }
exports:
  - name: stock_v1
    visibility: protected
    share_with: [app:reports]
    sql: select id from items where deleted_at is null
    columns: { id: uuid }
`

const deleteGuardReports = `
manifest: 1
name: Reports
slug: reports
imports: [warehouse.stock_v1]
queries:
  - id: q
    sql: select id from stock_v1
    rate_limit: 10/min
`

const deleteScheduledApp = `
manifest: 1
name: Standalone
slug: standalone
tables:
  pings:
    columns:
      note: { type: text, required: true }
actions:
  - id: ping
    kind: insert_data
    table: pings
    args: { note: {} }
schedules:
  - name: tick
    every: 1h
    action: ping
    args: { note: tick }
`

func TestDeleteAppRefusesLiveImporter(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, deleteGuardWarehouse)
	must(t, err)
	_, err = f.publish(t, f.wsA, f.builder, deleteGuardReports)
	must(t, err)
	wh, _ := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "warehouse")
	err = f.s.DeleteApp(ctx, wh.ID)
	if status(err) != 409 {
		t.Fatalf("delete exporter: %v", err)
	}
	if e, ok := AsError(err); !ok || !strings.Contains(e.Msg, "reports") {
		t.Fatalf("message: %v", err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.apps where id = $1`, wh.ID).Scan(&n))
	if n != 1 {
		t.Fatal("exporter removed")
	}
	reports, _ := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "reports")
	must(t, f.s.DeleteApp(ctx, reports.ID))
	must(t, f.s.DeleteApp(ctx, wh.ID))
}

func TestDeleteAppClearsScheduleAndOutbox(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, deleteScheduledApp)
	must(t, err)
	ev, _ := json.Marshal(events.Event{AppID: res.App.ID, Type: "app.test"})
	_, err = f.s.DB.Exec(ctx, `insert into flutics.event_outbox(event) values ($1)`, ev)
	must(t, err)
	must(t, f.s.DeleteApp(ctx, res.App.ID))
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.app_schedules where app_id = $1`, res.App.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("schedules left: %d", n)
	}
	var processed bool
	must(t, f.s.DB.QueryRow(ctx, `select processed_at is not null from flutics.event_outbox where event->>'app_id' = $1`, res.App.ID).Scan(&processed))
	if !processed {
		t.Fatal("outbox still pending")
	}
}

func TestDeleteWorkspaceIgnoresIntraWorkspaceImports(t *testing.T) {
	f := setup(t)
	ws, err := f.s.CreateWorkspace(ctx, f.org, "Del WS", "ws-del", f.owner.ID)
	must(t, err)
	pubWS := func(yaml string) {
		_, err := f.s.Publish(ctx, PublishInput{WorkspaceID: ws.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: f.perms(t, f.owner, ws), Trigger: "test"})
		must(t, err)
	}
	pubWS(strings.ReplaceAll(strings.ReplaceAll(deleteGuardWarehouse, "slug: warehouse", "slug: wh-del"), "app:reports", "app:rp-del"))
	pubWS(strings.ReplaceAll(strings.ReplaceAll(deleteGuardReports, "slug: reports", "slug: rp-del"), "warehouse.stock_v1", "wh-del.stock_v1"))
	pubWS(strings.ReplaceAll(deleteScheduledApp, "slug: standalone", "slug: sched-del"))
	// A cross-workspace importer blocks the delete before anything is removed.
	other, err := f.publish(t, f.wsA, f.owner, deleteScheduledApp)
	must(t, err)
	wh, _ := f.s.FindAppInWorkspace(ctx, WorkspaceID(ws.ID), "wh-del")
	_, err = f.s.DB.Exec(ctx, `insert into flutics.app_imports(importer_app_id, exporter_app_id, export_name, kind, org_id)
		select $1, $2, 'stock_v1', 'view', org_id from flutics.apps where id = $1`, other.App.ID, wh.ID)
	must(t, err)
	if err := f.s.DeleteWorkspace(ctx, ws.ID); status(err) != 409 {
		t.Fatalf("cross-workspace importer: %v", err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.apps where workspace_id = $1`, ws.ID).Scan(&n))
	if n != 3 {
		t.Fatalf("apps removed by refused delete: %d left", 3-n)
	}
	_, err = f.s.DB.Exec(ctx, `delete from flutics.app_imports where importer_app_id = $1`, other.App.ID)
	must(t, err)
	must(t, f.s.DeleteWorkspace(ctx, ws.ID))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.app_schedules s join flutics.apps a on a.id = s.app_id where a.workspace_id = $1`, ws.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("schedules left: %d", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.workspaces where id = $1`, ws.ID).Scan(&n))
	if n != 0 {
		t.Fatal("workspace still exists")
	}
}
