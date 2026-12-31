package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
)

func capture(fn func()) string {
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	b, _ := io.ReadAll(r)
	return string(b)
}

func TestPrintChanges(t *testing.T) {
	changes := []map[string]any{
		{"kind": "role", "action": "create", "name": "Support"},
		{"kind": "settings", "action": "update", "name": "agent.budget_per_hour"},
		{"kind": "group", "action": "noop", "name": "support"},
	}
	out := capture(func() { printChanges(changes, true) })
	want := "[dry-run] create role Support\n[dry-run] update settings agent.budget_per_hour\n[dry-run] noop group support\n"
	if out != want {
		t.Fatalf("output:\n%q\nwant:\n%q", out, want)
	}
	out = capture(func() { printChanges(nil, false) })
	if out != "no changes\n" {
		t.Fatalf("empty output: %q", out)
	}
}

func TestApplyConfigFlags(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	cfg := &client.Config{URL: "http://placeholder", Token: "t", Workspace: "ws-a"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"dry_run":true,"changes":[{"kind":"role","action":"create","name":"Support"}]}`)
	}))
	defer srv.Close()
	cfg.URL = srv.URL
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "flutics.config.yaml")
	if err := os.WriteFile(file, []byte("apiVersion: flutics/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := capture(func() {
		if err := applyConfig([]string{file, "--dry-run"}); err != nil {
			t.Fatal(err)
		}
	})
	if gotPath != "/api/v1/workspaces/ws-a/config/apply" {
		t.Fatalf("path: %q", gotPath)
	}
	if gotBody["dry_run"] != true {
		t.Fatalf("dry_run: %v", gotBody)
	}
	if !strings.Contains(out, "[dry-run] create role Support") {
		t.Fatalf("output: %q", out)
	}

	out = capture(func() {
		if err := applyConfig([]string{file, "--instance"}); err != nil {
			t.Fatal(err)
		}
	})
	if gotPath != "/api/v1/admin/config/apply" {
		t.Fatalf("instance path: %q", gotPath)
	}
	if !strings.Contains(out, "create role Support") {
		t.Fatalf("instance output: %q", out)
	}
}

func TestPrintPublishNoChangesOnlyOnSuccess(t *testing.T) {
	res := map[string]any{"summary": []any{}}
	if out := capture(func() { printPublish(res, false, true) }); out != "" {
		t.Fatalf("refused publish printed %q", out)
	}
	if out := capture(func() { printPublish(res, false, false) }); out != "no changes\n" {
		t.Fatalf("unchanged publish printed %q", out)
	}
}

func TestApplyConfigSendsLocalEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	t.Setenv("CRM_API_KEY", "placeholder-local")
	t.Setenv("CRM_UNSET", "")
	t.Setenv("CRM_OTHER", "placeholder-not-in-file")
	t.Setenv("DATABASE_URL", "placeholder-forbidden")
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"changes":[]}`)
	}))
	defer srv.Close()
	cfg := &client.Config{URL: srv.URL, Token: "t", Workspace: "ws-a"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "flutics.config.yaml")
	yaml := "apiVersion: flutics/v1\nsecrets:\n  - name: crm\n    value: { from_env: CRM_API_KEY }\n  - name: other\n    value: { from_env: CRM_UNSET }\n  - name: db\n    value: { from_env: DATABASE_URL }\n"
	if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	out := capture(func() {
		if err := applyConfig([]string{file}); err != nil {
			t.Fatal(err)
		}
	})
	env, _ := body["env"].(map[string]any)
	if len(env) != 1 || env["CRM_API_KEY"] != "placeholder-local" {
		t.Fatalf("env sent: %v", body["env"])
	}
	if strings.Contains(out, "placeholder-local") {
		t.Fatalf("output shows the value: %q", out)
	}
}
