package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/storage"
)

func TestPublishBundleLocalStorage(t *testing.T) {
	f := setup(t)
	dir := t.TempDir()
	f.s.Store = storage.NewDynamic(&storage.Local{Dir: dir})
	slug := "bundle-local-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yaml := fmt.Sprintf(`
manifest: 1
name: Bundle Local
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, yaml)
	must(t, err)
	key := fmt.Sprintf("%s/%s/app.js", pr.App.ID, pr.Version)
	p := filepath.Join(dir, filepath.FromSlash(key))
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("bundle file missing at %s: %v", p, err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.blobs where key = $1`, key).Scan(&n))
	if n != 0 {
		t.Fatalf("flutics.blobs row for %q, want none with local storage", key)
	}
}

func TestPublishBundlePostgresStorage(t *testing.T) {
	f := setup(t)
	f.s.Store = storage.NewDynamic(&storage.Postgres{DB: f.s.DB})
	slug := "bundle-pg-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	yaml := fmt.Sprintf(`
manifest: 1
name: Bundle PG
slug: %s
version: 1.0.0
tables:
  items:
    columns:
      title: { type: text, required: true }
    rls:
      select: "true"
      insert: "true"
`, slug)
	pr, err := f.publish(t, f.wsA, f.owner, yaml)
	must(t, err)
	key := fmt.Sprintf("%s/%s/app.js", pr.App.ID, pr.Version)
	var n int
	sys := org.WithSystem(ctx)
	must(t, f.s.DB.QueryRow(sys, `select count(*) from flutics.blobs where key = $1`, key).Scan(&n))
	if n != 1 {
		t.Fatalf("flutics.blobs rows for %q: %d, want 1", key, n)
	}
}
