package server

import (
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
)

const fixturePublicFormYAML = `
manifest: 1
name: Public Form Fixture
slug: fixture-public-form
access:
  external: true
  public: true
tables:
  signups:
    allow_anonymous: true
    columns:
      email: { type: text, required: true, max_length: 200 }
    rls:
      select: "current_user_kind() = 'internal'"
      insert: "current_user_kind() = 'anonymous'"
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

func publishPublicForm(t *testing.T, e *env, yaml string) {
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
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, err := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	must(t, err)

	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, fixturePublicFormYAML), core.SetAppAudienceInput{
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
	appBase := "/api/v1/w/ws-a/apps"

	if st := ext.do("GET", appBase, nil, nil); st != 403 {
		t.Fatalf("external list apps (panel): want 403, got %d", st)
	}
	if st := ext.do("GET", base+"/users", nil, nil); st != 403 {
		t.Fatalf("external users page: want 403, got %d", st)
	}
	if st := ext.do("POST", appBase+"/fixture-crm/queries/list_companies", map[string]any{}, nil); st != 403 {
		t.Fatalf("external unshared app: want 403, got %d", st)
	}
	if st := ext.do("POST", appBase+"/fixture-public-form/queries/ping", map[string]any{}, nil); st != 403 {
		t.Fatalf("external query without allow_external: want 403, got %d", st)
	}

	yamlOpen := strings.Replace(fixturePublicFormYAML, "sql: select 1 as ok", "sql: select 1 as ok\n    allow_external: true", 1)
	publishPublicForm(t, e, yamlOpen)
	if st := ext.do("POST", appBase+"/fixture-public-form/queries/ping", map[string]any{}, nil); st != 200 {
		t.Fatalf("external shared app query: want 200, got %d", st)
	}

	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{Mode: core.AudiencePublic, PublicEnabled: false})
	must(t, err)
	pub := "/api/v1/public/w/ws-a/apps/fixture-public-form"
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

func TestInviteSingleUse(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, raw, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "once@t.test", "Once", "", e.users["admin"].ID, []string{app.ID})
	must(t, err)
	if st := e.anon().do("POST", "/api/v1/auth/accept-invite", map[string]string{"token": raw, "password": "pw-123-abc"}, nil); st != 200 {
		t.Fatalf("first accept: %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/auth/accept-invite", map[string]string{"token": raw}, nil); st != 400 {
		t.Fatalf("second accept: want 400, got %d", st)
	}
}

func TestExternalOnPublicWithoutEnable(t *testing.T) {
	e := setup(t)
	yamlOpen := strings.Replace(fixturePublicFormYAML, "sql: select 1 as ok", "sql: select 1 as ok\n    allow_external: true", 1)
	publishPublicForm(t, e, yamlOpen)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "pubext@t.test", "X", "password-123", e.users["admin"].ID, nil)
	must(t, err)
	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: false,
	})
	must(t, err)
	ext := e.anon()
	var loginOut struct {
		CSRF string `json:"csrf_token"`
	}
	ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "pubext@t.test", "password": "password-123"}, &loginOut)
	ext.csrf = loginOut.CSRF
	if st := ext.do("POST", "/api/v1/w/ws-a/apps/fixture-public-form/queries/ping", map[string]any{}, nil); st != 403 {
		t.Fatalf("external on public without enable: want 403, got %d", st)
	}
}

func TestAnonymousRTRateLimit(t *testing.T) {
	e := setup(t)
	yamlOpen := strings.Replace(fixturePublicFormYAML, "  - id: ping\n    sql: select 1 as ok\n    allow_anonymous: true", "  - id: ping\n    sql: select 1 as ok\n    allow_external: true\n    allow_anonymous: true", 1)
	publishPublicForm(t, e, yamlOpen)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	e.svc.Cfg.DisableRateLimit = false
	e.svc.Limiter.Disabled = false
	tok, _, _ := auth.NewKeyRing(e.svc.Cfg.Secret, "").SignAppTokenWithLinkEpoch("", app.ID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	c := e.anon()
	c.bearer = tok
	path := scopedAppAPI("ws-a", "fixture-public-form", "/queries/ping")
	var last int
	for i := 0; i < 500; i++ { // stays below the 600/min per-user limit so the 429 is the public 120/min one
		last = c.do("POST", path, map[string]any{}, nil)
		if last == 429 {
			break
		}
	}
	if last != 429 {
		t.Fatalf("want 429 from anonymous rt rate limit, last=%d", last)
	}
}

func TestExternalBlockedFromMCP(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "nomcp@t.test", "N", "password-123", e.users["admin"].ID, []string{app.ID})
	must(t, err)
	ext := e.anon()
	var loginOut struct {
		CSRF string `json:"csrf_token"`
	}
	ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "nomcp@t.test", "password": "password-123"}, &loginOut)
	ext.csrf = loginOut.CSRF
	resp := ext.req("POST", "/mcp", strings.NewReader("{}"), "application/json")
	if resp.StatusCode != 403 {
		t.Fatalf("external MCP: want 403, got %d", resp.StatusCode)
	}
}

func TestAnonymousInsertWithoutSelectRLS(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, fixturePublicFormYAML), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	pub := "/api/v1/public/w/ws-a/apps/fixture-public-form"
	var out map[string]any
	if st := e.anon().do("POST", pub+"/actions/join", map[string]any{"args": map[string]any{"email": "anon@example.com"}}, &out); st != 200 {
		t.Fatalf("anonymous join: want 200, got %d", st)
	}
	rows, _ := out["rows"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows: %v", out)
	}
	row, _ := rows[0].(map[string]any)
	if row["ok"] != true {
		t.Fatalf("want ok:true, got %v", row)
	}
}

func TestSetAppAudienceJSONSnakeCase(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	admin := e.login("admin")
	body := `{"mode":"public","public_enabled":true,"members":[]}`
	st := admin.req("PUT", "/api/v1/w/ws-a/apps/"+app.ID+"/audience", strings.NewReader(body), "application/json").StatusCode
	if st != 200 {
		t.Fatalf("audience put: want 200, got %d", st)
	}
	aud, err := e.svc.GetAppAudience(ctx, app.ID)
	must(t, err)
	if aud.Mode != core.AudiencePublic || !aud.PublicEnabled {
		t.Fatalf("audience: %+v", aud)
	}
}

func TestAnonymousWriteRequiresTableFlag(t *testing.T) {
	e := setup(t)
	yamlNoTable := strings.Replace(fixturePublicFormYAML, "  signups:\n    allow_anonymous: true\n    columns:", "  signups:\n    columns:", 1)
	yamlOpen := yamlNoTable
	publishPublicForm(t, e, yamlOpen)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, yamlOpen), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	pub := "/api/v1/public/w/ws-a/apps/fixture-public-form"
	if st := e.anon().do("POST", pub+"/actions/join", map[string]any{"args": map[string]any{"email": "z@z.test"}}, nil); st != 403 {
		t.Fatalf("anonymous write without table allow_anonymous: want 403, got %d", st)
	}
}
