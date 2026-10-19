package server

import (
	"os"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/rbac"
	"github.com/meadow-platform/meadow/internal/seed"
)

func publishHomeworkExamples(t *testing.T, e *env) {
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	for _, slug := range []string{"homework-teacher", "homework"} {
		yaml, err := os.ReadFile("../../examples/" + slug + "/meadow.yaml")
		must(t, err)
		_, err = e.svc.Publish(ctx, core.PublishInput{
			WorkspaceID: e.wsA.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
			ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test",
		})
		must(t, err)
	}
	hw, _ := e.svc.FindApp(ctx, "homework")
	detail, err := e.svc.GetApp(ctx, e.wsA.ID, hw.Slug)
	must(t, err)
	_, err = e.svc.SetAppAudience(ctx, e.wsA.ID, hw.ID, e.users["admin"].ID, detail.Manifest, core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)
	must(t, seed.SeedHomeworkDemo(ctx, e.svc, e.wsA.ID, e.users["admin"].ID))
}

func TestHomeworkCapabilityLinkE2E(t *testing.T) {
	e := setup(t)
	publishHomeworkExamples(t, e)
	good := seed.HomeworkDemoToken
	if st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/homework/token", map[string]any{"link_token": good}, nil); st != 200 {
		t.Fatalf("valid link token: want 200, got %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/homework/token", map[string]any{"link_token": "not-a-real-link-token"}, nil); st != 403 {
		t.Fatalf("invalid link token: want 403, got %d", st)
	}
}
