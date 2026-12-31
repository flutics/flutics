package core

import (
	"os"
	"path/filepath"
	"testing"
)

func appsYAML(t *testing.T, app string) []byte {
	t.Helper()
	root := os.Getenv("FLUTICS_APPS_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "..", "flutics-apps", "publish-deps-wt")
	}
	p := filepath.Join(root, "apps", app, "flutics.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("apps manifest %s: %v (set FLUTICS_APPS_ROOT)", p, err)
	}
	return b
}

func TestPublishFluticsAppsChainPG(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	pub := func(app string) {
		t.Helper()
		_, err := f.s.Publish(ctx, PublishInput{
			WorkspaceID: f.wsA.ID, ManifestYAML: appsYAML(t, app), Bundle: []byte("x"),
			ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA), Trigger: "test", MarketplaceVerified: true,
		})
		if err != nil {
			t.Fatalf("%s publish: %v", app, err)
		}
	}
	chain := []string{"inventory", "shipping", "production", "sales", "billing", "inbox", "command-center", "import"}
	for _, app := range chain {
		pub(app)
	}
	for _, app := range chain {
		pub(app)
	}
}
