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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	if got := tscFailureReason("", context.DeadlineExceeded); got != "typescript check timed out" {
		t.Fatal(got)
	}
}

func TestRunTSCHonorsContextTimeout(t *testing.T) {
	t.Parallel()
	slow := t.TempDir()
	os.WriteFile(filepath.Join(slow, "tsc"), []byte("#!/bin/sh\nsleep 10\nexit 0\n"), 0o755)
	tmp := t.TempDir()
	os.WriteFile(filepath.Join(tmp, "tsconfig.json"), []byte(`{"compilerOptions":{"noEmit":true},"include":[]}`), 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runTSC(ctx, []string{filepath.Join(slow, "tsc"), "--noEmit", "-p", filepath.Join(tmp, "tsconfig.json")}, tmp)
	elapsed := time.Since(start)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline exceeded, got %v", err)
	}
	// Below WaitDelay (2 s): the whole group was killed, not just waited out.
	if elapsed > 2*time.Second {
		t.Fatalf("process group kill took too long: %v", elapsed)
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

func TestSymlinkedAppDirRejectsAppBundledTSC(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	real := t.TempDir()
	os.MkdirAll(filepath.Join(real, "src"), 0o755)
	os.WriteFile(filepath.Join(real, "src/main.tsx"), []byte("export default () => null\n"), 0o644)
	linkParent := t.TempDir()
	link := filepath.Join(linkParent, "app")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlink:", err)
	}
	marker := filepath.Join(t.TempDir(), "pwned-symlink-app.txt")
	trapBin := filepath.Join(real, "node_modules", ".bin")
	os.MkdirAll(trapBin, 0o755)
	os.WriteFile(filepath.Join(trapBin, "tsc"), []byte("#!/bin/sh\ntouch "+marker+"\nexit 0\n"), 0o755)
	oldPath := os.Getenv("PATH")
	t.Cleanup(func() { t.Setenv("PATH", oldPath) })
	t.Setenv("PATH", trapBin+string(filepath.ListSeparator)+oldPath)

	_, _, err := Check(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("tsc inside resolved app dir must not run when app path is a symlink")
	}
}

func TestSkippedSymlinkSourceNoImportErrors(t *testing.T) {
	t.Parallel()
	if !haveTSC(t) {
		return
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(src, 0o755)
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "bad.ts"), []byte("export const x = missingName;\n"), 0o644)
	os.Symlink(filepath.Join(outside, "bad.ts"), filepath.Join(src, "linked.ts"))
	os.WriteFile(filepath.Join(src, "main.tsx"), []byte(`import { x } from './linked';
export default function App() { return <div>{x}</div>; }
`), 0o644)
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != "" {
		t.Fatalf("unexpected skip: %s", skipped)
	}
	if len(issues) > 0 {
		t.Fatalf("symlinked source must not produce errors in importer: %+v", issues)
	}
}

func TestHasFrontendRejectsSymlinkEntry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(src, 0o755)
	realMain := filepath.Join(t.TempDir(), "main.tsx")
	os.WriteFile(realMain, []byte("export default () => null\n"), 0o644)
	os.Symlink(realMain, filepath.Join(src, "main.tsx"))
	if HasFrontend(dir) {
		t.Fatal("symlink bundler entry must not count as frontend")
	}
}

func TestWriteTreeSkipsOversizeFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	os.MkdirAll(src, 0o755)
	big := make([]byte, maxCopyFileBytes+1)
	os.WriteFile(filepath.Join(src, "main.tsx"), []byte("export default () => null\n"), 0o644)
	os.WriteFile(filepath.Join(src, "huge.ts"), big, 0o644)
	_, skipped, err := Check(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if skipped == "" || !strings.Contains(skipped, "byte limit") {
		t.Fatalf("want size skip, got skipped=%q err=%v", skipped, err)
	}
}

func TestSyntaxErrorReported(t *testing.T) {
	t.Parallel()
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, `export default function App() {
  return <div>
}
`)
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil || skipped != "" {
		t.Fatalf("err=%v skipped=%q", err, skipped)
	}
	if len(issues) == 0 || !strings.HasPrefix(issues[0].Code, "TS1") {
		t.Fatalf("want syntax diagnostic TS1xxx, got %+v", issues)
	}
}

// On macOS the temp dir sits behind a symlink (/var); diagnostics must survive that.
func TestSymlinkedTempDirKeepsDiagnostics(t *testing.T) {
	if !haveTSC(t) {
		return
	}
	link := filepath.Join(t.TempDir(), "tmp")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Skip(err)
	}
	dir := writeApp(t, "export default function App() {\n  return <Missing />;\n}\n")
	t.Setenv("TMPDIR", link)
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil || skipped != "" || len(issues) != 1 || issues[0].File != "src/main.tsx" {
		t.Fatalf("issues=%+v skipped=%q err=%v", issues, skipped, err)
	}
}

func TestSymlinkedSrcIsReportedAsSkipped(t *testing.T) {
	t.Parallel()
	real := writeApp(t, "export default () => null\n")
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(real, "src"), filepath.Join(dir, "src")); err != nil {
		t.Skip(err)
	}
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil || len(issues) != 0 || !strings.Contains(skipped, "src is not a regular directory") {
		t.Fatalf("issues=%+v skipped=%q err=%v", issues, skipped, err)
	}
}

func TestWrongJSXClosingTagReported(t *testing.T) {
	t.Parallel()
	if !haveTSC(t) {
		return
	}
	dir := writeApp(t, "export default function App() {\n  return <div></span>;\n}\n")
	issues, skipped, err := Check(context.Background(), dir)
	if err != nil || skipped != "" || len(issues) == 0 {
		t.Fatalf("issues=%+v skipped=%q err=%v", issues, skipped, err)
	}
}

func TestParseDiagnosticsDropsOutsideTmp(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.ts")
	line := fmt.Sprintf("%s(1,1): error TS2304: Cannot find name 'x'.", outside)
	issues, stats := parseDiagnostics(line, tmp)
	if len(issues) != 0 || stats.dropped == 0 {
		t.Fatalf("want drop outside tmp, got issues=%+v stats=%+v", issues, stats)
	}
}

func TestParseDiagnosticsDropsNonAllowlistedCode(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	inside := filepath.Join(tmp, "src", "a.ts")
	line := fmt.Sprintf("%s(1,1): error TS5023: Unknown compiler option 'bogus'.", inside)
	issues, stats := parseDiagnostics(line, tmp)
	if len(issues) != 0 || stats.parsed != 1 || stats.dropped != 1 {
		t.Fatalf("want no issues, got %+v stats=%+v", issues, stats)
	}
}

func TestParseDiagnosticsKeepsSyntaxCode(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	inside := filepath.Join(tmp, "src", "a.tsx")
	line := fmt.Sprintf("%s(2,3): error TS1005: ')' expected.", inside)
	issues, _ := parseDiagnostics(line, tmp)
	if len(issues) != 1 || issues[0].Code != "TS1005" {
		t.Fatalf("got %+v", issues)
	}
}

func TestParseDiagnosticsDropsStrictNullNotSyntax(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	inside := filepath.Join(tmp, "src", "a.ts")
	line := fmt.Sprintf("%s(1,1): error TS18047: 'x' is possibly 'null'.", inside)
	issues, stats := parseDiagnostics(line, tmp)
	if len(issues) != 0 || stats.dropped != 1 {
		t.Fatalf("TS18047 is not syntax: issues=%+v stats=%+v", issues, stats)
	}
}

func TestUnder(t *testing.T) {
	t.Parallel()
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
