package typecheck

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/scaffold"
)

func haveTSC(t *testing.T) bool {
	t.Helper()
	if _, err := exec.LookPath("tsc"); err == nil {
		return true
	}
	if _, err := exec.LookPath("npx"); err == nil {
		return true
	}
	if os.Getenv("CI") != "" {
		t.Fatal("tsc/npx required in CI")
	}
	t.Skip("no tsc or npx on PATH")
	return false
}

func writeApp(t *testing.T, main string) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "flutics.yaml"), []byte("manifest: 1\nname: T\nslug: t\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "src/main.tsx"), []byte(main), 0o644)
	return dir
}

func TestUseAppRouteQueryField(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `import { useAppRoute } from '@flutics/sdk';
export default function App() {
  const { query } = useAppRoute();
  return <div>{query}</div>;
}
`)
	issues, _, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 {
		t.Fatalf("expected 1 issue, got %+v", issues)
	}
	iss := issues[0]
	if iss.File != "src/main.tsx" || iss.Line != 3 {
		t.Fatalf("want src/main.tsx:3, got %s:%d %+v", iss.File, iss.Line, iss)
	}
}

func TestMissingComponentImport(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `export default function App() {
  return <Grid />;
}
`)
	issues, _, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) == 0 {
		t.Fatal("expected missing Grid diagnostic")
	}
	iss := issues[0]
	if iss.File != "src/main.tsx" || iss.Line != 2 {
		t.Fatalf("want src/main.tsx:2, got %s:%d %+v", iss.File, iss.Line, issues)
	}
}

func TestDOMGlobalUsedAsJSXComponent(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `export default function App() {
  return <Image src="x" />;
}
`)
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != "" {
		t.Fatal("skipped:", skipped)
	}
	if len(issues) == 0 {
		t.Fatal("expected JSX diagnostic for capitalized DOM global Image")
	}
	iss := issues[0]
	if iss.File != "src/main.tsx" || iss.Line != 2 || iss.Code != "TS2786" {
		t.Fatalf("want src/main.tsx:2 TS2786, got %s:%d %+v", iss.File, iss.Line, issues)
	}
}

func TestJSXDomGlobalsTable(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	bad := []struct{ name, tag string }{
		{"Image", "Image"},
		{"Text", "Text"},
		{"Option", "Option"},
		{"Selection", "Selection"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeApp(t, fmt.Sprintf(`export default function App() {
  return <%s />;
}
`, tc.tag))
			issues, skipped, err := Check(context.Background(), dir)
			if err != nil || skipped != "" {
				t.Fatalf("err=%v skipped=%q", err, skipped)
			}
			if len(issues) != 1 || issues[0].Code != "TS2786" {
				t.Fatalf("want TS2786: %+v", issues)
			}
		})
	}
	good := []struct {
		name string
		main string
	}{
		{"errorBoundary", `import { Component } from 'react';
export default function App() {
  return <Boundary><Child /></Boundary>;
}
class Boundary extends Component<{ children: any }, { err: Error | null }> {
  state = { err: null as Error | null };
  static getDerivedStateFromError(err: Error) { return { err }; }
  render() { return this.state.err ? <div /> : this.props.children; }
}
function Child() { return <p>ok</p>; }`,
		},
		{"functionWithKey", `export default function Row() { return <Item key="a" />; }
function Item(props: { key?: string }) { return <span>{props.key}</span>; }`,
		},
		{"antdButton", `import { Button } from 'antd';
export default function App() { return <Button type="primary">Save</Button>; }`,
		},
	}
	for _, tc := range good {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeApp(t, tc.main)
			issues, skipped, err := Check(context.Background(), dir)
			if err != nil || skipped != "" {
				t.Fatalf("err=%v skipped=%q", err, skipped)
			}
			if len(issues) > 0 {
				t.Fatalf("unexpected: %+v", issues)
			}
		})
	}
}

func TestUnknownSDKExport(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `import { notAnExport } from '@flutics/sdk';
export default function App() { return <div />; }
`)
	issues, _, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) == 0 || !strings.Contains(issues[0].Message, "notAnExport") {
		t.Fatalf("expected missing export: %+v", issues)
	}
}

func TestCleanAppPasses(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `import { useAppRoute } from '@flutics/sdk';
export default function App() {
  const { path, search } = useAppRoute();
  return <div>{path}{search}</div>;
}
`)
	issues, _, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) > 0 {
		t.Fatalf("unexpected issues: %+v", issues)
	}
}

func TestRelativeImportsIgnored(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "shared"), 0o755)
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "shared/x.ts"), []byte("export const x = 1;\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "src/data.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dir, "src/legacy.js"), []byte("export default {};\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "src/main.tsx"), []byte(`import { x } from '../shared/x';
import data from './data.json';
import leg from './legacy.js';
export default function App() { return <div>{x}{String(data)}{leg}</div>; }
`), 0o644)
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != "" {
		t.Fatal(skipped)
	}
	if len(issues) > 0 {
		t.Fatalf("relative/asset imports must not fail isolated check: %+v", issues)
	}
}

func TestMaliciousAppTSCNotRun(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `export default function App() { return <div />; }`)
	marker := filepath.Join(t.TempDir(), "pwned.txt")
	trapBin := filepath.Join(dir, "node_modules", ".bin")
	os.MkdirAll(trapBin, 0o755)
	trap := filepath.Join(trapBin, "tsc")
	script := "#!/bin/sh\ntouch " + marker + "\nexit 0\n"
	os.WriteFile(trap, []byte(script), 0o755)

	oldPath := os.Getenv("PATH")
	t.Cleanup(func() { t.Setenv("PATH", oldPath) })
	t.Setenv("PATH", trapBin+string(filepath.ListSeparator)+oldPath)

	issues, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("malicious app tsc was executed")
	}
	if skipped != "" && len(issues) == 0 {
		t.Skip("tsc skipped:", skipped)
	}
	if len(issues) > 0 {
		t.Fatalf("clean app should pass, got %+v", issues)
	}
}

func TestTSCInsideAppDirUsesNpx(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `export default function App() { return <div />; }`)
	marker := filepath.Join(t.TempDir(), "pwned-app-tsc.txt")
	appTsc := filepath.Join(dir, "bin")
	os.MkdirAll(appTsc, 0o755)
	os.WriteFile(filepath.Join(appTsc, "tsc"), []byte("#!/bin/sh\ntouch "+marker+"\nexit 0\n"), 0o755)

	oldPath := os.Getenv("PATH")
	t.Cleanup(func() { t.Setenv("PATH", oldPath) })
	t.Setenv("PATH", appTsc+string(filepath.ListSeparator)+oldPath)

	issues, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("tsc inside app dir must not run")
	}
	if skipped != "" && len(issues) > 0 {
		t.Fatalf("unexpected issues when skipped: %s %+v", skipped, issues)
	}
	_ = issues
}

func TestFakeFailingTSCSkips(t *testing.T) {
	dir := writeApp(t, `export default function App() { return <div />; }`)
	fakeBin := t.TempDir()
	os.WriteFile(filepath.Join(fakeBin, "tsc"), []byte("#!/bin/sh\nexit 2\n"), 0o755)
	oldPath := os.Getenv("PATH")
	t.Cleanup(func() { t.Setenv("PATH", oldPath) })
	t.Setenv("PATH", fakeBin+string(filepath.ListSeparator)+filepath.Join(fakeBin, "missing-npx-only"))

	_, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped == "" {
		t.Fatal("expected skip when tsc exits with no diagnostics")
	}
}

func TestTscFailureReasonTimeout(t *testing.T) {
	if got := tscFailureReason("", context.DeadlineExceeded); got != "typescript check timed out" {
		t.Fatal(got)
	}
}

func TestRunTSCHonorsContextTimeout(t *testing.T) {
	slow := t.TempDir()
	os.WriteFile(filepath.Join(slow, "tsc"), []byte("#!/bin/sh\nsleep 10\nexit 0\n"), 0o755)
	tmp := t.TempDir()
	os.WriteFile(filepath.Join(tmp, "tsconfig.json"), []byte(`{"compilerOptions":{"noEmit":true},"include":[]}`), 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := runTSC(ctx, []string{filepath.Join(slow, "tsc"), "--noEmit", "-p", filepath.Join(tmp, "tsconfig.json")}, tmp)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline exceeded, got %v", err)
	}
}

func TestSkippedWithoutTSC(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "src/main.tsx"), []byte("export default () => null\n"), 0o644)
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty"))
	_, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped == "" {
		t.Fatal("expected skip when no tsc/npx")
	}
}

func TestStarterTemplatePasses(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	files, err := scaffold.Files("starter-test", "Starter", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for p, content := range files {
		full := filepath.Join(dir, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(content), 0o644)
	}
	issues, _, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) > 0 {
		t.Fatalf("starter: %+v", issues)
	}
}

func TestTemplatesPass(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	for _, tmpl := range []string{"approvals", "dashboard", "inbox"} {
		t.Run(tmpl, func(t *testing.T) {
			files, err := scaffold.Files("tmpl-"+tmpl, "T", tmpl)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for p, content := range files {
				full := filepath.Join(dir, p)
				os.MkdirAll(filepath.Dir(full), 0o755)
				os.WriteFile(full, []byte(content), 0o644)
			}
			issues, _, err := Check(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(issues) > 0 {
				t.Fatalf("%s: %+v", tmpl, issues)
			}
		})
	}
}

func TestApplyAsWarning(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `import { useAppRoute } from '@flutics/sdk';
export default function App() {
  const { query } = useAppRoute();
  return <div>{query}</div>;
}
`)
	rep := map[string]any{"ok": true, "errors": []manifest.Issue{}, "warnings": []manifest.Issue{}}
	Apply(context.Background(), dir, rep, false)
	if rep["ok"] != true {
		t.Fatal("publish-style apply must not clear ok")
	}
	w, _ := rep["warnings"].([]manifest.Issue)
	if len(w) == 0 {
		t.Fatal("expected warnings")
	}
}

func TestApplyCheckFailureDoesNotError(t *testing.T) {
	dir := writeApp(t, `export default () => null`)
	t.Setenv("PATH", filepath.Join(t.TempDir(), "empty"))
	rep := map[string]any{"ok": true, "warnings": []manifest.Issue{}}
	Apply(context.Background(), dir, rep, false)
	w, _ := rep["warnings"].([]manifest.Issue)
	if len(w) == 0 || !strings.Contains(w[0].Message, "type check skipped") {
		t.Fatalf("expected skip warning, got %+v", w)
	}
}

func TestUnder(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "a", "tsc")
	os.MkdirAll(filepath.Dir(inside), 0o755)
	if !under(inside, root) {
		t.Fatal("expected under")
	}
	outside := filepath.Join(filepath.Dir(root), "other")
	if under(outside, root) {
		t.Fatal("expected not under")
	}
}
