package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

type fixture struct {
	s                                         *Service
	org                                       string
	wsA, wsB                                  *Workspace
	owner, alice, bob, carol, viewer, builder *User
}

var ctx = context.Background()

func setup(t *testing.T) *fixture {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "core")
	s := New(pool, st, cfg)
	f := &fixture{s: s}
	org, err := s.DefaultOrgID(ctx)
	must(t, err)
	f.org = org
	mkUser := func(email string) *User {
		u, err := s.CreateUser(ctx, org, email, strings.Split(email, "@")[0], "password-123", "local", nil)
		must(t, err)
		return u
	}
	f.owner, f.alice, f.bob, f.carol, f.viewer, f.builder = mkUser("owner@t.test"), mkUser("alice@t.test"), mkUser("bob@t.test"), mkUser("carol@t.test"), mkUser("viewer@t.test"), mkUser("builder@t.test")
	f.wsA, err = s.CreateWorkspace(ctx, org, "WS A", "ws-a", f.owner.ID)
	must(t, err)
	f.wsB, err = s.CreateWorkspace(ctx, org, "WS B", "ws-b", f.owner.ID)
	must(t, err)
	bind := func(u *User, role string) {
		must(t, s.AddMember(ctx, f.wsA.ID, u.ID, "local"))
		must(t, s.SetSubjectRoles(ctx, f.wsA.ID, "user", u.ID, []string{s.BuiltinRoleID(ctx, role)}))
	}
	bind(f.alice, "Member")
	bind(f.bob, "Member")
	bind(f.viewer, "Viewer")
	bind(f.builder, "Builder")
	g, err := s.CreateGroup(ctx, f.wsA.ID, "Sales Ops", "", "local", nil)
	must(t, err)
	must(t, s.SetGroupMembers(ctx, f.wsA.ID, g.ID, []string{f.carol.ID}))
	must(t, s.SetSubjectRoles(ctx, f.wsA.ID, "group", g.ID, []string{s.BuiltinRoleID(ctx, "Member")}))
	must(t, s.EnsureInstanceAdmins(ctx))
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func createConnection(s *Service, ctx context.Context, wsID, userID string, in ConnectionInput) (*ConnectionInfo, error) {
	admin, err := s.CreateAdminConnection(ctx, userID, AdminConnectionInput{
		ConnectionInput: in,
		Availability:    "selected",
		WorkspaceIDs:    []string{wsID},
	})
	if err != nil {
		return nil, err
	}
	if err := s.EnableWorkspaceConnection(ctx, wsID, userID, admin.ID, in.Name, "", nil); err != nil {
		return nil, err
	}
	return s.getConnection(ctx, wsID, admin.ID)
}

func (f *fixture) perms(t *testing.T, u *User, ws *Workspace) rbac.Set {
	p, err := rbac.Effective(ctx, f.s.DB, u.ID, ws.ID)
	must(t, err)
	return p
}

func (f *fixture) publish(t *testing.T, ws *Workspace, actor *User, yaml string) (*PublishResult, error) {
	t.Helper()
	return f.s.Publish(ctx, PublishInput{WorkspaceID: ws.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: actor.ID, Perms: f.perms(t, actor, ws), Trigger: "test"})
}

func (f *fixture) publishAllowRaw(t *testing.T, ws *Workspace, actor *User, yaml string) (*PublishResult, error) {
	t.Helper()
	return f.s.Publish(ctx, PublishInput{WorkspaceID: ws.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: actor.ID, Perms: f.perms(t, actor, ws), Trigger: "test", AllowRawSQL: true})
}

func (f *fixture) ident(t *testing.T, u *User, ws *Workspace) *Identity {
	id, err := f.s.LoadIdentity(ctx, u.ID, ws.ID)
	must(t, err)
	return id
}

func status(err error) int {
	if e, ok := AsError(err); ok {
		return e.Status
	}
	if err != nil {
		return 500
	}
	return 200
}

const notesApp = `
manifest: 1
name: Notes
slug: notes
tables:
  notes:
    columns:
      body: { type: text, required: true, max_length: 500 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "true"
      insert: "owner_id = current_user_id()"
      update: "owner_id = current_user_id() or has_group('sales-ops')"
      delete: "has_group('sales-ops')"
queries:
  - id: list_notes
    sql: select n.id, n.body, n.owner_id, u.name as owner from notes n left join flutics_users u on u.id = n.owner_id order by n.created_at
    rate_limit: 1000/min
  - id: mine
    sql: select id from notes where owner_id = :user_id
    rate_limit: 1000/min
actions:
  - id: create_note
    kind: insert_data
    table: notes
    args: { body: {}, owner_id: { optional: true } }
    rate_limit: 1000/min
  - id: update_note
    kind: merge_data
    table: notes
    args: { id: {}, body: {} }
    rate_limit: 1000/min
  - id: delete_note
    kind: delete_data
    table: notes
    args: { id: {} }
    rate_limit: 1000/min
`

func TestQueryActionRLS(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	app := res.App.ID
	alice, bob, carol := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA), f.ident(t, f.carol, f.wsA)

	r, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": "hello"}, alice, nil)
	must(t, err)
	noteID := r.Rows[0]["id"].(string)
	if r.Rows[0]["owner_id"] != f.alice.ID {
		t.Fatalf("owner default not applied: %v", r.Rows[0])
	}
	// Inserting a row owned by someone else violates the insert policy.
	if _, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": "x", "owner_id": f.bob.ID}, alice, nil); status(err) != 403 {
		t.Fatalf("expected 403 from RLS insert policy, got %v", err)
	}
	// Bob cannot update Alice's note; Carol (sales-ops) can.
	if _, err := f.s.RunAction(ctx, app, "update_note", map[string]any{"id": noteID, "body": "hacked"}, bob, nil); status(err) != 403 {
		t.Fatalf("expected 403 when RLS blocks update, got %v", err)
	}
	if _, err := f.s.RunAction(ctx, app, "update_note", map[string]any{"id": noteID, "body": "edited"}, carol, nil); err != nil {
		t.Fatalf("sales-ops update: %v", err)
	}
	q, err := f.s.RunQuery(ctx, app, "list_notes", nil, bob)
	must(t, err)
	if q.RowCount != 1 || q.Rows[0]["body"] != "edited" || q.Rows[0]["owner"] != "alice" {
		t.Fatalf("unexpected rows: %+v", q.Rows)
	}
	// Session args are injected server side and cannot be supplied by clients.
	if _, err := f.s.RunQuery(ctx, app, "mine", map[string]any{"user_id": f.alice.ID}, bob); status(err) != 400 {
		t.Fatalf("session arg override must be rejected, got %v", err)
	}
	mine, err := f.s.RunQuery(ctx, app, "mine", nil, bob)
	must(t, err)
	if mine.RowCount != 0 {
		t.Fatal("bob owns no notes")
	}
	if _, err := f.s.RunQuery(ctx, app, "drop_everything", nil, bob); status(err) != 404 {
		t.Fatal("undeclared queries must 404")
	}
	if _, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": strings.Repeat("x", 501)}, alice, nil); status(err) != 400 {
		t.Fatal("max_length must be enforced")
	}
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": noteID}, bob, nil); status(err) != 403 {
		t.Fatal("bob may not delete")
	}
	if _, err := f.s.RunAction(ctx, app, "delete_note", map[string]any{"id": noteID}, carol, nil); err != nil {
		t.Fatal(err)
	}
	// The per-app role cannot see the control plane.
	rt, err := f.s.runtimeFor(ctx, app)
	must(t, err)
	tx, err := f.s.beginSession(ctx, rt, alice, true, 5*time.Second)
	must(t, err)
	_, err = tx.Exec(ctx, "select * from flutics.users")
	tx.Rollback(ctx)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("app role must not read flutics.users: %v", err)
	}
}

func TestPublishDestructiveNeedsForce(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	dropped := strings.Replace(notesApp, "      owner_id: { type: user, default: $user_id }\n", "", 1)
	dropped = strings.ReplaceAll(dropped, "owner_id = current_user_id()", "true")
	dropped = strings.Replace(dropped, ", owner_id: { optional: true }", "", 1)
	dropped = strings.Replace(dropped, "n.owner_id, u.name as owner from notes n left join flutics_users u on u.id = n.owner_id", "n.body as owner from notes n", 1)
	dropped = strings.Replace(dropped, "where owner_id = :user_id", "where created_by = :user_id", 1)
	if _, err := f.publish(t, f.wsA, f.owner, dropped); status(err) != 409 {
		t.Fatalf("destructive publish without force must 409, got %v", err)
	}
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(dropped), Bundle: []byte("x"), ActorID: f.owner.ID,
		Perms: f.perms(t, f.owner, f.wsA), Force: true})
	must(t, err)
}

func TestPublishPermissions(t *testing.T) {
	f := setup(t)
	if _, err := f.publish(t, f.wsA, f.alice, notesApp); status(err) != 403 {
		t.Fatalf("members cannot publish, got %v", err)
	}
	if _, err := f.publish(t, f.wsA, f.builder, notesApp); err != nil {
		t.Fatalf("builders can publish: %v", err)
	}
	ds := "manifest: 1\nkind: dataset\nname: Rates\nslug: rates\ntables:\n  rates:\n    visibility: public\n    columns: { cur: text }\n    rls: { select: \"true\" }\n"
	if _, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(ds), ActorID: f.builder.ID, Perms: f.perms(t, f.builder, f.wsA)}); status(err) != 403 {
		t.Fatalf("datasets are admin-owned, got %v", err)
	}
	if _, err := f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(ds), ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)}); err != nil {
		t.Fatalf("admins publish datasets: %v", err)
	}
}

func TestEffectivePermissions(t *testing.T) {
	f := setup(t)
	if p := f.perms(t, f.owner, f.wsA); len(p) != len(rbac.All()) {
		t.Fatalf("owner should have all permissions, got %v", p.List())
	}
	v := f.perms(t, f.viewer, f.wsA)
	if !v.Has(rbac.AppsRead) || v.Has(rbac.AppsExecute) || v.Has(rbac.UsersRead) {
		t.Fatalf("viewer perms wrong: %v", v.List())
	}
	if c := f.perms(t, f.carol, f.wsA); !c.Has(rbac.AppsExecute) {
		t.Fatal("carol gets Member via her group")
	}
	if p := f.perms(t, f.alice, f.wsB); len(p) != 0 {
		t.Fatal("non-members have no permissions")
	}
	must(t, f.s.SetUserStatus(ctx, f.alice.ID, "suspended"))
	if p := f.perms(t, f.alice, f.wsA); len(p) != 0 {
		t.Fatal("suspended users have no permissions")
	}
}

func TestPublishTypechecksQueries(t *testing.T) {
	f := setup(t)
	bad := strings.Replace(notesApp, "select id from notes where owner_id = :user_id", "select id from notes where no_such_column = :user_id", 1)
	_, err := f.publish(t, f.wsA, f.owner, bad)
	if status(err) != 422 || !strings.Contains(err.Error(), "no_such_column") {
		t.Fatalf("publish with a broken query must 422, got %v", err)
	}
	if _, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("notes")); err == nil {
		t.Fatal("failed publish must not create the app")
	}
}
