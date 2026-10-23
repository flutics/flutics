package updater

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestApplySnapshotAndWatchtower(t *testing.T) {
	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/update" && r.Method == http.MethodPost {
			called = true
			if r.Header.Get("Authorization") != "Bearer test-token" {
				t.Errorf("auth %q", r.Header.Get("Authorization"))
			}
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()

	script := filepath.Join(t.TempDir(), "pg_dump")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.UpdaterURL = srv.URL
	cfg.UpdaterToken = "test-token"
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = "postgres://example"
	svc := &core.Service{Cfg: cfg}
	u := New(svc, nil)
	u.PGDumpPath = script
	if _, err := u.Apply(context.Background(), "user-1"); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("watchtower not called")
	}
}

func TestGetStatusDisabledWithoutImage(t *testing.T) {
	cfg := config.Load()
	cfg.UpdateImage = ""
	cfg.UpdateCheck = false
	cfg.UpdateCheckOffBy = "MEADOW_UPDATE_IMAGE"
	st, err := New(&core.Service{Cfg: cfg}, nil).GetStatus(context.Background())
	if err != nil || st.Enabled || st.DisabledBy != "MEADOW_UPDATE_IMAGE" || st.ManualCheckAvailable {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestForceCheckStoresError(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "updater")
	cfg.UpdateImage = "example/meadow"
	svc := core.New(pool, st, cfg)
	u := New(svc, nil)
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return nil, fmt.Errorf("registry down")
	})
	if err := u.ForceCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	view, err := u.GetStatus(context.Background())
	if err != nil || view.LastError == "" {
		t.Fatalf("%+v %v", view, err)
	}
}

func TestApplyNotConfigured(t *testing.T) {
	u := New(&core.Service{Cfg: config.Load()}, nil)
	if _, err := u.Apply(context.Background(), "u"); err != ErrNotConfigured {
		t.Fatalf("%v", err)
	}
}

func TestPruneBackups(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("pre-update-%d.dump", i)), []byte("x"), 0o600)
	}
	u := New(&core.Service{Cfg: config.Load()}, nil)
	u.pruneBackups(dir, 3)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("kept %d", len(entries))
	}
}

func TestSplitImage(t *testing.T) {
	if reg, repo := splitImage("ghcr.io/org/meadow"); reg != "ghcr.io" || repo != "org/meadow" {
		t.Fatalf("%s %s", reg, repo)
	}
	if reg, repo := splitImage("example/meadow"); reg != "docker.io" || repo != "example/meadow" {
		t.Fatalf("%s %s", reg, repo)
	}
}
