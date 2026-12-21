package server

import (
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

const scheduleHTTPManifest = `manifest: 1
name: Sched HTTP
slug: sched-http
tables:
  pings:
    columns:
      note: { type: text, required: true }
    rls: { select: "true", insert: "true" }
actions:
  - id: ping
    kind: insert_data
    table: pings
    args: { note: {} }
schedules:
  - name: tick
    every: 1m
    action: ping
    args: { note: hi }
`

func TestAppScheduleRoutesRejectReadOnly(t *testing.T) {
	e := setup(t)
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(scheduleHTTPManifest),
		Bundle: []byte("export default function App(){return null}"), ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
	base := "/api/v1/w/ws-a/apps/sched-http/schedules"
	owner, builder, viewer, member := e.login("owner"), e.login("builder"), e.login("viewer"), e.login("member")

	if st := viewer.do("GET", base, nil, nil); st != 200 {
		t.Fatalf("viewer GET: %d", st)
	}
	for _, c := range []*client{viewer, member} {
		if st := c.do("PATCH", base+"/tick", map[string]any{"enabled": false}, nil); st != 403 {
			t.Fatalf("PATCH read-only: %d", st)
		}
		if st := c.do("POST", base+"/tick/run", nil, nil); st != 403 {
			t.Fatalf("run read-only: %d", st)
		}
	}
	if st := owner.do("PATCH", base+"/tick", map[string]any{"enabled": false}, nil); st != 200 {
		t.Fatalf("owner PATCH: %d", st)
	}
	if st := builder.do("POST", base+"/tick/run", nil, nil); st != 200 {
		t.Fatalf("builder run: %d", st)
	}
	if st := owner.do("PATCH", base+"/nope", map[string]any{"enabled": true}, nil); st != 404 {
		t.Fatalf("unknown schedule: %d", st)
	}
	if st := owner.do("PATCH", base+"/tick", map[string]any{}, nil); st != 400 {
		t.Fatalf("missing enabled: %d", st)
	}
}
