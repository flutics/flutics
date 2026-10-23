package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
)

func TestAmbiguousAppSlugRuntimeAPI(t *testing.T) {
	e := setup(t)
	yaml, err := os.ReadFile("testdata/fixture-crm/meadow.yaml")
	must(t, err)
	must(t, e.svc.AddMember(ctx, e.wsB.ID, e.users["owner"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", e.users["owner"].ID, []string{e.svc.BuiltinRoleID(ctx, "Owner")}))
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsB.ID)
	_, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsB.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)

	c := e.login("member")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := c.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("app token: %d", st)
	}
	rt := e.anon()
	rt.bearer, rt.origin = tok.Token, "http://content.test"
	var body map[string]any
	st := rt.do("POST", "/api/v1/rt/apps/fixture-crm/queries/list_deals", map[string]any{"args": map[string]any{"limit": 1}}, &body)
	if st != 409 || !strings.Contains(ErrorMessageFromJSON(body), "ambiguous") {
		t.Fatalf("ambiguous slug on rt API: status=%d body=%v", st, body)
	}
}

func TestContentOriginServesBothSlugPaths(t *testing.T) {
	e := setup(t)
	yaml, err := os.ReadFile("testdata/fixture-crm/meadow.yaml")
	must(t, err)
	must(t, e.svc.AddMember(ctx, e.wsB.ID, e.users["owner"].ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", e.users["owner"].ID, []string{e.svc.BuiltinRoleID(ctx, "Owner")}))
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsB.ID)
	_, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsB.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)

	h := e.content.Config.Handler
	for _, path := range []string{"/apps/fixture-crm/", "/apps/ws-b/fixture-crm/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "meadow-config") {
			t.Fatalf("%s: missing host page", path)
		}
	}
}
