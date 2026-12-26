package server

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/storage"
)

func TestServeAppBundleFromLocalStore(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	e.svc.Store = storage.NewDynamic(&storage.Local{Dir: dir})
	slug := "bundle-srv-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yaml := []byte(fmt.Sprintf(`manifest: 1
name: Bundle Serve
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug))
	perms, err := rbac.Effective(ctx, e.svc.DB, e.users["owner"].ID, e.wsA.ID)
	must(t, err)
	bundle := []byte("export default function App(){return 'local-store'}")
	pr, err := e.svc.Publish(ctx, core.PublishInput{
		WorkspaceID: e.wsA.ID, ManifestYAML: yaml, Bundle: bundle,
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test",
	})
	must(t, err)
	path := fmt.Sprintf("/w/ws-a/apps/%s/v/%s/app.js", slug, pr.Version)
	resp, err := http.Get(e.content.URL + path)
	must(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != string(bundle) {
		t.Fatalf("bundle serve: %d %q", resp.StatusCode, body)
	}
	key := fmt.Sprintf("%s/%s/app.js", pr.App.ID, pr.Version)
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(key))); err != nil {
		t.Fatalf("bundle not on disk: %v", err)
	}
}

func TestServeLegacyBlobOnlyBundle(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	e.svc.Store = storage.NewDynamic(&storage.Local{Dir: dir})
	var appID, ver, key string
	must(t, e.svc.DB.QueryRow(ctx, `select a.id, v.version, v.bundle_key from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.slug = 'fixture-crm' and a.workspace_id = $1`, e.wsA.ID).Scan(&appID, &ver, &key))
	if key == "" {
		t.Fatal("fixture-crm has no bundle_key")
	}
	legacy := []byte("export default function App(){return 'legacy-blob'}")
	sys := org.WithSystem(ctx)
	_, err := e.svc.DB.Exec(sys, `delete from flutics.blobs where key = $1`, key)
	must(t, err)
	_, err = e.svc.DB.Exec(sys, `insert into flutics.blobs(key, data, content_type, org_id)
		select $1, $2, 'text/javascript', org_id from flutics.apps where id = $3`, key, legacy, appID)
	must(t, err)
	path := fmt.Sprintf("/w/ws-a/apps/fixture-crm/v/%s/app.js", ver)
	resp, err := http.Get(e.content.URL + path)
	must(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != string(legacy) {
		t.Fatalf("legacy blob serve: %d %q", resp.StatusCode, body)
	}
}
