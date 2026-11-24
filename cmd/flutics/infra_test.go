package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/client"
)

type infraCall struct {
	path string
	auth string
	body map[string]any
}

type infraRecorder struct {
	mu    sync.Mutex
	calls []infraCall
}

func (r *infraRecorder) record(req *http.Request) map[string]any {
	var body map[string]any
	if req.Body != nil {
		json.NewDecoder(req.Body).Decode(&body)
	}
	r.mu.Lock()
	r.calls = append(r.calls, infraCall{path: req.URL.Path, auth: req.Header.Get("Authorization"), body: body})
	r.mu.Unlock()
	return body
}

func (r *infraRecorder) snapshot() []infraCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]infraCall(nil), r.calls...)
}

func newInfraServer(t *testing.T, dir string, rec *infraRecorder, respond func(dryRun bool) map[string]any) {
	t.Helper()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := rec.record(r)
		dry, _ := body["dry_run"].(bool)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(respond(dry))
	}))
	t.Cleanup(srv.Close)
	cfg := &client.Config{URL: srv.URL, Token: "pat-test", Workspace: "ws-a"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
}

func changesResponse(dry bool, changes []map[string]any) map[string]any {
	return map[string]any{"ok": true, "dry_run": dry, "changes": changes}
}

func writeInfraConfig(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "flutics.config.yaml")
	if err := os.WriteFile(p, []byte("apiVersion: flutics/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func withoutTerminal(t *testing.T) {
	t.Helper()
	old := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = old
		r.Close()
	})
}

func TestInfraInitWritesFilesAndRefusesOverwrite(t *testing.T) {
	dir := t.TempDir()
	var err error
	out := capture(func() { err = infraInit([]string{"--dir", dir}) })
	if err != nil {
		t.Fatal(err)
	}
	yamlPath := filepath.Join(dir, "flutics.config.yaml")
	gitignore := filepath.Join(dir, ".gitignore")
	if !strings.Contains(out, yamlPath) || !strings.Contains(out, gitignore) {
		t.Fatalf("paths not printed: %q", out)
	}
	body, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "apiVersion: flutics/v1") || !strings.Contains(string(body), "budget_per_hour") {
		t.Fatalf("starter yaml: %s", body)
	}
	ign, err := os.ReadFile(gitignore)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ign), "flutics.config.local.yaml") {
		t.Fatalf("gitignore: %s", ign)
	}

	err = infraInit([]string{"--dir", dir})
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("overwrite without --force: %v", err)
	}
	if err := infraInit([]string{"--dir", dir, "--force"}); err != nil {
		t.Fatal(err)
	}
}

func TestInfraPlanExitCodeOnDrift(t *testing.T) {
	dir := t.TempDir()
	file := writeInfraConfig(t, dir)
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, []map[string]any{{"kind": "role", "action": "create", "name": "Support"}})
	})

	var err error
	out := capture(func() { err = infraPlan([]string{file}) })
	if err != nil {
		t.Fatalf("plan with drift must not fail: %v", err)
	}
	if !strings.Contains(out, "[dry-run] create role Support") {
		t.Fatalf("plan output: %q", out)
	}
	if !strings.Contains(out, "not no-op") {
		t.Fatalf("summary: %q", out)
	}
	calls := rec.snapshot()
	if len(calls) != 1 {
		t.Fatalf("calls: %d", len(calls))
	}
	if calls[0].path != "/api/v1/workspaces/ws-a/config/apply" {
		t.Fatalf("path: %q", calls[0].path)
	}
	if calls[0].auth != "Bearer pat-test" {
		t.Fatalf("auth: %q", calls[0].auth)
	}
	if calls[0].body["dry_run"] != true {
		t.Fatalf("dry_run: %v", calls[0].body)
	}
}

func TestInfraPlanExitCodeOnNoop(t *testing.T) {
	dir := t.TempDir()
	file := writeInfraConfig(t, dir)
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, []map[string]any{{"kind": "group", "action": "noop", "name": "support"}})
	})

	var err error
	out := capture(func() { err = infraPlan([]string{file}) })
	if err != nil {
		t.Fatalf("noop plan: %v", err)
	}
	if !strings.Contains(out, "no drift") {
		t.Fatalf("summary: %q", out)
	}
}

func TestInfraPlanFileFlagOverridesPositionalFile(t *testing.T) {
	dir := t.TempDir()
	positional := filepath.Join(dir, "positional.yaml")
	explicit := filepath.Join(dir, "explicit.yaml")
	if err := os.WriteFile(positional, []byte("apiVersion: flutics/v1\nworkspace: positional\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(explicit, []byte("apiVersion: flutics/v1\nworkspace: explicit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, nil)
	})

	var err error
	capture(func() { err = infraPlan([]string{positional, "--file", explicit}) })
	if err != nil {
		t.Fatal(err)
	}
	calls := rec.snapshot()
	if len(calls) != 1 || calls[0].body["yaml"] != "apiVersion: flutics/v1\nworkspace: explicit\n" {
		t.Fatalf("--file did not win over positional file: %+v", calls)
	}
}

func TestInfraApplyFileFlagAlone(t *testing.T) {
	dir := t.TempDir()
	explicit := filepath.Join(dir, "explicit.yaml")
	body := "apiVersion: flutics/v1\nworkspace: ws-a\n"
	if err := os.WriteFile(explicit, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, nil)
	})
	withoutTerminal(t)

	var err error
	capture(func() { err = infraApply([]string{"--file", explicit, "--auto-approve"}) })
	if err != nil {
		t.Fatal(err)
	}
	calls := rec.snapshot()
	if len(calls) != 2 || calls[0].body["yaml"] != body || calls[1].body["yaml"] != body {
		t.Fatalf("--file was not used for apply: %+v", calls)
	}
}

func TestInfraPlanPrintsBlockedSCIMChange(t *testing.T) {
	dir := t.TempDir()
	file := writeInfraConfig(t, dir)
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return map[string]any{
			"ok":       true,
			"dry_run":  dry,
			"changes":  []any{map[string]any{"kind": "group", "action": "blocked", "name": "support"}},
			"warnings": []string{"group support is managed by SCIM and its members cannot be changed"},
		}
	})

	var err error
	out := capture(func() { err = infraPlan([]string{file}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[dry-run] blocked group support") || !strings.Contains(out, "warning: group support is managed by SCIM") {
		t.Fatalf("blocked SCIM plan output: %q", out)
	}
}

func TestInfraApplyRefusesWithoutAutoApprove(t *testing.T) {
	dir := t.TempDir()
	file := writeInfraConfig(t, dir)
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, []map[string]any{{"kind": "role", "action": "create", "name": "Support"}})
	})
	withoutTerminal(t)

	var err error
	capture(func() { err = infraApply([]string{file}) })
	if err == nil || !strings.Contains(err.Error(), "--auto-approve") {
		t.Fatalf("refusal: %v", err)
	}
	if calls := rec.snapshot(); len(calls) != 1 {
		t.Fatalf("apply must stop after the plan, got %d calls", len(calls))
	}
}

func TestInfraApplyAutoApproveSkipsPrompt(t *testing.T) {
	dir := t.TempDir()
	file := writeInfraConfig(t, dir)
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(dry bool) map[string]any {
		return changesResponse(dry, []map[string]any{{"kind": "role", "action": "create", "name": "Support"}})
	})
	withoutTerminal(t)

	var err error
	out := capture(func() { err = infraApply([]string{file, "--auto-approve"}) })
	if err != nil {
		t.Fatal(err)
	}
	calls := rec.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls: %d", len(calls))
	}
	if calls[0].body["dry_run"] != true || calls[1].body["dry_run"] != false {
		t.Fatalf("dry-run sequence: %v", calls)
	}
	for _, c := range calls {
		if c.auth != "Bearer pat-test" {
			t.Fatalf("auth: %q", c.auth)
		}
	}
	if strings.Contains(out, "Apply these changes?") {
		t.Fatalf("prompt shown: %q", out)
	}
	if !strings.Contains(out, "1 change(s) applied") {
		t.Fatalf("result: %q", out)
	}
}

func TestInfraImportWritesExport(t *testing.T) {
	dir := t.TempDir()
	rec := &infraRecorder{}
	newInfraServer(t, dir, rec, func(bool) map[string]any {
		return map[string]any{"yaml": "apiVersion: flutics/v1\n", "warnings": []string{"connections are informational"}}
	})

	outFile := filepath.Join(dir, "exported.yaml")
	if err := infraImport([]string{"-o", outFile}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "apiVersion: flutics/v1\n" {
		t.Fatalf("file: %q", body)
	}

	out := capture(func() {
		if err := infraImport([]string{"-o", "-"}); err != nil {
			t.Fatal(err)
		}
	})
	if out != "apiVersion: flutics/v1\n" {
		t.Fatalf("stdout: %q", out)
	}
	for _, c := range rec.snapshot() {
		if c.path != "/api/v1/workspaces/ws-a/config/export" || c.auth != "Bearer pat-test" {
			t.Fatalf("export request: %+v", c)
		}
	}
}

// A real repo already has a .gitignore; init must extend it, not shadow or
// overwrite it.
func TestInfraInitPreservesExistingGitignore(t *testing.T) {
	dir := t.TempDir()
	gitignore := filepath.Join(dir, ".gitignore")
	original := "# mine\nnode_modules/\n.env\n"
	if err := os.WriteFile(gitignore, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := infraInit([]string{"--dir", dir}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(gitignore)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "node_modules/") || !strings.Contains(string(body), "# mine") {
		t.Fatalf("existing rules lost: %s", body)
	}
	if !strings.Contains(string(body), "flutics.config.local.yaml") {
		t.Fatalf("flutics lines not added: %s", body)
	}
	// Running again must not duplicate the appended lines.
	if err := infraInit([]string{"--dir", dir, "--force"}); err != nil {
		t.Fatal(err)
	}
	again, err := os.ReadFile(gitignore)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(again), "flutics.config.local.yaml") != 1 {
		t.Fatalf("duplicated gitignore lines: %s", again)
	}
}
