package server

import (
	"encoding/json"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/rbac"
)

func TestDeleteAppHTTPAudits(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	const yaml = `
manifest: 1
name: Solo
slug: solo-del
tables:
  items:
    columns:
      title: { type: text }
actions:
  - id: noop
    kind: insert_data
    table: items
    args: { title: {} }
`
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	res, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
	ev, _ := json.Marshal(events.Event{AppID: res.App.ID, Type: "app.test"})
	_, err = e.svc.DB.Exec(ctx, `insert into flutics.event_outbox(event) values ($1)`, ev)
	must(t, err)
	if st := owner.do("DELETE", "/api/v1/w/ws-a/apps/solo-del", nil, nil); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	var actorID, targetID string
	must(t, e.svc.DB.QueryRow(ctx, `select actor_id::text, target_id from flutics.audit_events where workspace_id = $1 and action = 'app.delete' and target_id = 'solo-del' order by ts desc limit 1`,
		e.wsA.ID).Scan(&actorID, &targetID))
	if actorID != e.users["owner"].ID || targetID != "solo-del" {
		t.Fatalf("audit actor=%s target=%s", actorID, targetID)
	}
}

func TestDeleteWorkspaceHTTP(t *testing.T) {
	e := setup(t)
	owner, member := e.login("owner"), e.login("member")
	ws, err := e.svc.CreateWorkspace(ctx, e.org, "Trash", "ws-trash", e.users["owner"].ID)
	must(t, err)
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, ws.ID)
	pub := func(yaml string) {
		_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: ws.ID, ManifestYAML: []byte(yaml), Bundle: []byte("x"),
			ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
		must(t, err)
	}
	pub(`
manifest: 1
name: Warehouse
slug: wh-trash
tables:
  items:
    columns: { title: { type: text } }
exports:
  - name: stock_v1
    visibility: protected
    share_with: [app:rp-trash]
    sql: select id from items where deleted_at is null
    columns: { id: uuid }
`)
	pub(`manifest: 1
name: Reports
slug: rp-trash
imports: [wh-trash.stock_v1]
queries:
  - id: q
    sql: select id from stock_v1
    rate_limit: 10/min
`)
	must(t, e.svc.AddMember(ctx, ws.ID, e.users["member"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, ws.ID, "user", e.users["member"].ID, []string{e.svc.BuiltinRoleID(ctx, "Member")}))
	if st := member.do("DELETE", "/api/v1/workspaces/ws-trash", nil, nil); st != 403 {
		t.Fatalf("member delete workspace: %d", st)
	}
	if st := owner.do("DELETE", "/api/v1/workspaces/ws-trash", nil, nil); st != 200 {
		t.Fatalf("owner delete workspace: %d", st)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.workspaces where slug = 'ws-trash'`).Scan(&n))
	if n != 0 {
		t.Fatal("workspace still exists")
	}
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'workspace.delete' and target_id = 'ws-trash' and outcome = 'ok'`).Scan(&n))
	if n != 1 {
		t.Fatalf("workspace.delete audits: %d", n)
	}
}
