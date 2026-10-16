package server

import (
	"strings"
	"testing"

	"github.com/flutics/meadow/internal/core"
	"github.com/flutics/meadow/internal/manifest"
	"github.com/flutics/meadow/internal/rbac"
)

const waitlistYAML = `
manifest: 1
name: Waitlist
slug: waitlist
access:
  external: true
  public: true
tables:
  signups:
    columns:
      email: { type: text, required: true, max_length: 200 }
    rls:
      select: "true"
      insert: "true"
queries:
  - id: ping
    sql: select 1 as ok
    allow_anonymous: true
actions:
  - id: join
    kind: insert_data
    table: signups
    args:
      email: { type: text, required: true }
    allow_anonymous: true
  - id: staff_join
    kind: insert_data
    table: signups
    args:
      email: { type: text, required: true }
    allow_external: true
`

func publishWaitlist(t *testing.T, e *env, yaml string) {
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
}

func mustManifest(t *testing.T, yaml string) *manifest.Manifest {
	m, err := manifest.Parse([]byte(yaml))
	must(t, err)
	vr := manifest.Validate(m)
	if !vr.OK() {
		t.Fatal(vr.Error())
	}
	return m
}

func TestExternalAndPublicAccess(t *testing.T) {
	e := setup(t)
	publishWaitlist(t, e, waitlistYAML)
	app, err := e.svc.FindApp(ctx, "waitlist")
	must(t, err)

	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, waitlistYAML), core.SetAppAudienceInput{
		Mode: core.AudienceExternal,
	})
	must(t, err)

	_, _, err = e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "student@t.test", "Student", "password-123", e.users["admin"].ID, []string{app.ID})
	must(t, err)
	ext := e.anon()
	var loginOut struct {
		CSRF string `json:"csrf_token"`
	}
	if st := ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "student@t.test", "password": "password-123"}, &loginOut); st != 200 {
		t.Fatalf("external login: %d", st)
	}
	ext.csrf = loginOut.CSRF
	base := "/api/v1/workspaces/ws-a"

	if st := ext.do("GET", base+"/apps", nil, nil); st != 403 {
		t.Fatalf("external list apps (panel): want 403, got %d", st)
	}
	if st := ext.do("GET", base+"/users", nil, nil); st != 403 {
		t.Fatalf("external users page: want 403, got %d", st)
	}
	if st := ext.do("POST", base+"/apps/sales-crm/queries/list_companies", map[string]any{}, nil); st != 403 {
		t.Fatalf("external unshared app: want 403, got %d", st)
	}
	if st := ext.do("POST", base+"/apps/waitlist/queries/ping", map[string]any{}, nil); st != 403 {
		t.Fatalf("external query without allow_external: want 403, got %d", st)
	}

	yamlOpen := strings.Replace(waitlistYAML, "sql: select 1 as ok", "sql: select 1 as ok\n    allow_external: true", 1)
	publishWaitlist(t, e, yamlOpen)
	if st := ext.do("POST", base+"/apps/waitlist/queries/ping", map[string]any{}, nil); st != 200 {
		t.Fatalf("external shared app query: want 200, got %d", st)
	}

	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{Mode: core.AudiencePublic, PublicEnabled: false})
	must(t, err)
	pub := "/api/v1/public/workspaces/ws-a/apps/waitlist"
	if st := e.anon().do("POST", pub+"/queries/ping", map[string]any{}, nil); st != 403 {
		t.Fatalf("anonymous without admin flag: want 403, got %d", st)
	}

	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{Mode: core.AudiencePublic, PublicEnabled: true})
	must(t, err)
	if st := e.anon().do("POST", pub+"/queries/ping", map[string]any{}, nil); st != 200 {
		t.Fatalf("anonymous query: want 200, got %d", st)
	}
	if st := e.anon().do("POST", pub+"/actions/staff_join", map[string]any{"args": map[string]any{"email": "x@y.test"}}, nil); st != 403 {
		t.Fatalf("anonymous disallowed action: want 403, got %d", st)
	}
	if st := e.anon().do("POST", pub+"/actions/join", map[string]any{"args": map[string]any{"email": "a@b.test"}}, nil); st != 200 {
		t.Fatalf("anonymous allowed action: want 200, got %d", st)
	}
}
