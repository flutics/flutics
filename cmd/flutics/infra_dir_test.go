package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/client"
)

// newDirServer serves both the apply/export endpoints and the workspace list,
// so a directory run can be exercised end to end.
func newDirServer(t *testing.T, dir string, rec *infraRecorder, respond func(path string, req map[string]any) (int, any)) {
	t.Helper()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := rec.record(r)
		status, out := respond(r.URL.Path, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	cfg := &client.Config{URL: srv.URL, Token: "pat-test", Workspace: "cfg-ws"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
}

// writeDirLayout creates platform.yaml plus two tenant documents, and files the
// glob must ignore.
func writeDirLayout(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "workspaces", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"platform.yaml":            "apiVersion: flutics/v1\nbranding:\n  company_name: Acme\n",
		"workspaces/alpha.yaml":    "apiVersion: flutics/v1\nsettings:\n  sharing_enabled: true\n",
		"workspaces/bravo.yaml":    "apiVersion: flutics/v1\n",
		"workspaces/notes.txt":     "ignored\n",
		"workspaces/deeper/x.yaml": "nested, not a tenant\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCollectTargetsDirectoryOrderAndScope(t *testing.T) {
	dir := writeDirLayout(t)
	targets, err := collectTargets(dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 3 {
		t.Fatalf("want 3 targets, got %d: %+v", len(targets), targets)
	}
	if !targets[0].Instance || filepath.Base(targets[0].File) != "platform.yaml" {
		t.Fatalf("first target should be instance platform.yaml: %+v", targets[0])
	}
	if targets[1].Workspace != "alpha" || targets[2].Workspace != "bravo" {
		t.Fatalf("workspace order: %+v", targets[1:])
	}
	if targets[1].Instance {
		t.Fatalf("tenant document marked instance: %+v", targets[1])
	}
}

func TestCollectTargetsSingleFileKeepsScope(t *testing.T) {
	p := filepath.Join(t.TempDir(), "one.yaml")
	if err := os.WriteFile(p, []byte("apiVersion: flutics/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The single-file path must still honour --instance and --workspace: a
	// directory rewrite that dropped them would silently change scope.
	targets, err := collectTargets(p, "ws-a", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Instance || targets[0].Workspace != "ws-a" {
		t.Fatalf("workspace scope lost: %+v", targets)
	}
	inst, err := collectTargets(p, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(inst) != 1 || !inst[0].Instance {
		t.Fatalf("instance scope lost: %+v", inst)
	}
}

func TestCollectTargetsRejectsScopeFlagsOnDirectory(t *testing.T) {
	dir := writeDirLayout(t)
	if _, err := collectTargets(dir, "", true); err == nil || !strings.Contains(err.Error(), "--instance") {
		t.Fatalf("--instance on a directory should be rejected: %v", err)
	}
	if _, err := collectTargets(dir, "ws-a", false); err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Fatalf("--workspace on a directory should be rejected: %v", err)
	}
}

func TestCollectTargetsEmptyDirectory(t *testing.T) {
	if _, err := collectTargets(t.TempDir(), "", false); err == nil || !strings.Contains(err.Error(), "no config documents") {
		t.Fatalf("want a clear empty-directory error, got %v", err)
	}
}

func TestTargetWorkspacePrefersDocumentThenFilename(t *testing.T) {
	cfg := &client.Config{Workspace: "cfg-ws"}
	// A directory filename only supplies a default tenant, so an explicit
	// workspace: in the document wins over it.
	got, err := targetWorkspace(cfg, configTarget{File: "workspaces/alpha.yaml", Workspace: "alpha"},
		[]byte("apiVersion: flutics/v1\nworkspace: override\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "override" {
		t.Fatalf("document workspace should win over a filename: %q", got)
	}
	got, err = targetWorkspace(cfg, configTarget{File: "workspaces/alpha.yaml", Workspace: "alpha"},
		[]byte("apiVersion: flutics/v1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got != "alpha" {
		t.Fatalf("filename fallback: %q", got)
	}
	if got, err = targetWorkspace(cfg, configTarget{File: "platform.yaml", Instance: true}, []byte("apiVersion: flutics/v1\n")); err != nil || got != "" {
		t.Fatalf("instance target should have no workspace: %q %v", got, err)
	}
}

// A flag is an explicit instruction and must outrank the document, which is what
// single-file --workspace did before directories existed. Testing only one of the
// two (as the case above does) hid the regression this pins: the flag used to be
// passed in as t.Workspace, indistinguishable from a filename.
func TestWorkspaceFlagOutranksDocument(t *testing.T) {
	cfg := &client.Config{Workspace: "cfg-ws"}
	p := filepath.Join(t.TempDir(), "one.yaml")
	body := "apiVersion: flutics/v1\nworkspace: from-document\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	targets, err := collectTargets(p, "from-flag", false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := targetWorkspace(cfg, targets[0], []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if got != "from-flag" {
		t.Fatalf("--workspace must outrank the document: got %q, want from-flag", got)
	}

	// Without the flag the document still wins over the logged-in default.
	targets, err = collectTargets(p, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err = targetWorkspace(cfg, targets[0], []byte(body)); err != nil {
		t.Fatal(err)
	}
	if got != "from-document" {
		t.Fatalf("document should win without a flag: got %q", got)
	}
}

func TestInfraPlanDirectoryPlansEveryDocument(t *testing.T) {
	dir := writeDirLayout(t)
	rec := &infraRecorder{}
	newDirServer(t, dir, rec, func(path string, req map[string]any) (int, any) {
		return 200, changesResponse(true, nil)
	})

	var err error
	out := capture(func() { err = infraPlan([]string{dir}) })
	if err != nil {
		t.Fatal(err)
	}
	calls := rec.snapshot()
	if len(calls) != 3 {
		t.Fatalf("want one plan call per document, got %d: %+v", len(calls), calls)
	}
	// The instance document goes to the admin endpoint, tenants to their own.
	if calls[0].path != "/api/v1/admin/config/apply" {
		t.Fatalf("platform.yaml should plan at instance scope: %s", calls[0].path)
	}
	if calls[1].path != "/api/v1/workspaces/alpha/config/apply" {
		t.Fatalf("alpha path: %s", calls[1].path)
	}
	if !strings.Contains(out, "platform.yaml") || !strings.Contains(out, "alpha.yaml") {
		t.Fatalf("plan output should name each file: %q", out)
	}
}

func TestInfraApplyDirectoryPlansAllBeforeWriting(t *testing.T) {
	dir := writeDirLayout(t)
	rec := &infraRecorder{}
	// Fail the second document's plan: nothing may be applied.
	var dry int
	newDirServer(t, dir, rec, func(path string, req map[string]any) (int, any) {
		if isDry, _ := req["dry_run"].(bool); isDry {
			dry++
			if dry == 2 {
				return 422, map[string]any{"error": map[string]any{"code": "invalid", "message": "boom"}}
			}
			return 200, changesResponse(true, nil)
		}
		return 200, changesResponse(false, nil)
	})

	var err error
	capture(func() { err = infraApply([]string{dir, "--auto-approve"}) })
	if err == nil {
		t.Fatal("a failing document should abort the run")
	}
	for _, c := range rec.snapshot() {
		if isDry, _ := c.body["dry_run"].(bool); !isDry {
			t.Fatalf("applied despite a failed plan: %+v", c)
		}
	}
}

func TestInfraImportDirWritesLayout(t *testing.T) {
	dir := t.TempDir()
	outDir := t.TempDir()
	rec := &infraRecorder{}
	newDirServer(t, dir, rec, func(path string, req map[string]any) (int, any) {
		if path == "/api/v1/workspaces" {
			return 200, []map[string]any{{"slug": "alpha"}, {"slug": "bravo"}}
		}
		return 200, map[string]any{"yaml": "apiVersion: flutics/v1\n", "warnings": []any{}}
	})

	var err error
	capture(func() { err = infraImport([]string{"--dir", outDir}) })
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"platform.yaml", "workspaces/alpha.yaml", "workspaces/bravo.yaml"} {
		if _, err := os.Stat(filepath.Join(outDir, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestInfraImportDirRejectsScopeFlags(t *testing.T) {
	dir := t.TempDir()
	rec := &infraRecorder{}
	newDirServer(t, dir, rec, func(path string, req map[string]any) (int, any) {
		return 200, map[string]any{"yaml": "", "warnings": []any{}}
	})
	for _, args := range [][]string{
		{"--dir", t.TempDir(), "--instance"},
		{"--dir", t.TempDir(), "--workspace", "alpha"},
	} {
		var err error
		capture(func() { err = infraImport(args) })
		if err == nil || !strings.Contains(err.Error(), "--dir") {
			t.Fatalf("%v should be rejected, got %v", args, err)
		}
	}
}
