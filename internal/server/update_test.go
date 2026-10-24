package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/updater"
	"github.com/meadow-platform/meadow/internal/version"
)

func TestUpdateAdminOnly(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/admin/update", nil, nil); st != 403 {
		t.Fatalf("member get update: %d", st)
	}
	if st := member.do("POST", "/api/v1/admin/update/check", nil, nil); st != 403 {
		t.Fatalf("member check: %d", st)
	}
	if st := member.do("POST", "/api/v1/admin/update/apply", nil, nil); st != 403 {
		t.Fatalf("member apply: %d", st)
	}
}

func TestUpdateForceCheckHTTP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	e.svc.Cfg.UpdateImage = "example/meadow"
	e.svc.Cfg.UpdateCheck = false
	e.svc.Cfg.UpdateCheckOffBy = "MEADOW_UPDATE_CHECK"
	version.Version = "v1.0.0"
	u := updater.New(e.svc, nil)
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return []string{"1.0.0", "1.2.0"}, nil
	})
	api := New(e.svc)
	api.Upd = u
	e.srv.Config.Handler = api.Handler()
	var st map[string]any
	if code := owner.do("POST", "/api/v1/admin/update/check", nil, &st); code != 200 {
		t.Fatalf("check %d", code)
	}
	if st["update_available"] != true || st["latest_version"] != "1.2.0" {
		t.Fatalf("%v", st)
	}
	if code := owner.do("POST", "/api/v1/admin/update/check", nil, nil); code != 429 {
		t.Fatalf("throttle %d", code)
	}
}

func TestUpdateCheckHTTP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	e.svc.Cfg.UpdateImage = "example/meadow"
	e.svc.Cfg.UpdateCheck = true
	e.svc.Cfg.UpdateCheckOffBy = ""
	version.Version = "v1.0.0"
	u := updater.New(e.svc, nil)
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return []string{"1.0.0", "1.2.0"}, nil
	})
	if err := u.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	api := New(e.svc)
	api.Upd = u
	e.srv.Config.Handler = api.Handler()
	var st map[string]any
	if code := owner.do("GET", "/api/v1/admin/update", nil, &st); code != 200 {
		t.Fatalf("get %d", code)
	}
	if st["update_available"] != true || st["latest_version"] != "1.2.0" {
		t.Fatalf("%v", st)
	}
}

func TestUpdateApplyHTTP(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	var called sync.WaitGroup
	called.Add(1)
	wt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/update" {
			called.Done()
		}
		w.WriteHeader(204)
	}))
	defer wt.Close()
	script := filepath.Join(t.TempDir(), "pg_dump")
	os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	e.svc.Cfg.UpdateImage = "example/meadow"
	e.svc.Cfg.UpdateCheck = true
	e.svc.Cfg.UpdateCheckOffBy = ""
	e.svc.Cfg.UpdaterURL = wt.URL
	e.svc.Cfg.UpdaterToken = "secret"
	e.svc.Cfg.DataDir = t.TempDir()
	version.Version = "v1.0.0"
	u := updater.New(e.svc, nil)
	u.PGDumpPath = script
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return []string{"1.2.0"}, nil
	})
	u.Check(context.Background())
	api := New(e.svc)
	api.Upd = u
	e.srv.Config.Handler = api.Handler()
	var out map[string]any
	if code := owner.do("POST", "/api/v1/admin/update/apply", nil, &out); code != 202 {
		t.Fatalf("apply %d", code)
	}
	if out["snapshot"] == nil || out["status"] != "started" {
		t.Fatalf("%v", out)
	}
	done := make(chan struct{})
	go func() {
		called.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watchtower not called")
	}
}

func TestUpdateApplyInProgress(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	block := make(chan struct{})
	wt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/update" {
			<-block
		}
		w.WriteHeader(204)
	}))
	defer wt.Close()
	script := filepath.Join(t.TempDir(), "pg_dump")
	os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	e.svc.Cfg.UpdateImage = "example/meadow"
	e.svc.Cfg.UpdateCheck = true
	e.svc.Cfg.UpdateCheckOffBy = ""
	e.svc.Cfg.UpdaterURL = wt.URL
	e.svc.Cfg.UpdaterToken = "secret"
	e.svc.Cfg.DataDir = t.TempDir()
	version.Version = "v1.0.0"
	u := updater.New(e.svc, nil)
	u.PGDumpPath = script
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return []string{"1.2.0"}, nil
	})
	u.Check(context.Background())
	api := New(e.svc)
	api.Upd = u
	e.srv.Config.Handler = api.Handler()
	go func() {
		owner.do("POST", "/api/v1/admin/update/apply", nil, nil)
	}()
	time.Sleep(50 * time.Millisecond)
	if code := owner.do("POST", "/api/v1/admin/update/apply", nil, nil); code != 409 {
		t.Fatalf("second apply %d", code)
	}
	close(block)
}

func TestUpdateApplyPgDumpError(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	script := filepath.Join(t.TempDir(), "pg_dump")
	os.WriteFile(script, []byte("#!/bin/sh\necho 'pg_dump: error: query would be affected by row-level security' >&2\nexit 1\n"), 0o755)
	e.svc.Cfg.UpdateImage = "example/meadow"
	e.svc.Cfg.UpdateCheck = true
	e.svc.Cfg.UpdateCheckOffBy = ""
	e.svc.Cfg.UpdaterURL = "http://127.0.0.1:1"
	e.svc.Cfg.UpdaterToken = "secret"
	e.svc.Cfg.DataDir = t.TempDir()
	version.Version = "v1.0.0"
	u := updater.New(e.svc, nil)
	u.PGDumpPath = script
	u.SetTagFetcher(func(ctx context.Context, client *http.Client, image string) ([]string, error) {
		return []string{"1.2.0"}, nil
	})
	u.Check(context.Background())
	api := New(e.svc)
	api.Upd = u
	e.srv.Config.Handler = api.Handler()
	resp := owner.req("POST", "/api/v1/admin/update/apply", nil, "application/json")
	defer resp.Body.Close()
	if resp.StatusCode != 500 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	errObj, _ := body["error"].(map[string]any)
	if errObj == nil || !strings.Contains(strings.ToLower(fmt.Sprint(errObj["message"])), "row-level security") {
		t.Fatalf("body %v", body)
	}
}
