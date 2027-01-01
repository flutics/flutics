// Package typecheck runs the TypeScript compiler on an app frontend in an
// isolated temp dir so untrusted app trees never execute local tooling.
package typecheck

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/scaffold"
)

// typescriptVersion is pinned for npx fallback (first run may download).
const typescriptVersion = "5.8.3"

//go:embed ambient.d.ts
var ambientTypes string

const tsconfig = `{
  "compilerOptions": {
    "target": "ES2020",
    "lib": ["ES2020", "DOM", "DOM.Iterable"],
    "jsx": "react-jsx",
    "moduleResolution": "bundler",
    "module": "ESNext",
    "types": [],
    "skipLibCheck": true,
    "strict": false,
    "strictNullChecks": true,
    "noEmit": true
  },
  "include": ["src/**/*", "types/**/*"]
}
`

// Issue is a filtered TypeScript diagnostic relative to the app dir.
type Issue struct {
	File    string
	Line    int
	Col     int
	Code    string
	Message string
}

// PathLineCol returns path:line:col with forward slashes.
func (i Issue) PathLineCol() string {
	return fmt.Sprintf("%s:%d:%d", filepath.ToSlash(i.File), i.Line, i.Col)
}

// ManifestMessage returns the message suffix with TS code.
func (i Issue) ManifestMessage() string {
	return fmt.Sprintf("%s (%s)", i.Message, i.Code)
}

var diagRe = regexp.MustCompile(`^(.+)\((\d+),(\d+)\): error (TS\d+): (.+)$`)
var relModRe = regexp.MustCompile(`Cannot find module '(\.[^']*)'`)

// allowedTS reports only errors that tend to crash the app at runtime; ambient
// `any` deps hide most strictness noise.
var allowedTS = map[string]bool{
	"TS2304": true, // cannot find name
	"TS2552": true, // cannot find name (did you mean)
	"TS2339": true, // property does not exist
	"TS2551": true, // property does not exist (did you mean)
	"TS2305": true, // module has no exported member
	"TS2724": true, // no exported member
	"TS2614": true, // no exported member
	"TS2307": true, // cannot find module
	"TS2604": true, // JSX element type is not a constructor
	"TS2607": true, // JSX element class does not support attributes
	"TS2786": true, // JSX component type is not valid
}

// HasFrontend reports whether dir has a bundler entry (src/main.tsx, …).
func HasFrontend(dir string) bool {
	_, err := bundler.Entry(dir)
	return err == nil
}

// Check type-checks the app frontend under dir. skipped is set when tsc cannot
// run or fails without diagnostics; that is not an error. Issues are relative paths under dir.
func Check(ctx context.Context, dir string) (issues []Issue, skipped string, err error) {
	if !HasFrontend(dir) {
		return nil, "", nil
	}
	appDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", err
	}
	tmp, err := os.MkdirTemp("", "flutics-tsc-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(tmp)

	if err := writeTree(appDir, tmp); err != nil {
		return nil, "", err
	}
	tsc, skipped, err := resolveTSC(appDir, tmp)
	if err != nil || skipped != "" {
		return nil, skipped, err
	}
	out, runErr := runTSC(ctx, tsc, tmp)
	issues, parsed := parseDiagnostics(out, tmp)
	if runErr != nil && len(issues) == 0 {
		if parsed > 0 {
			return nil, "", nil
		}
		return nil, tscFailureReason(out, runErr), nil
	}
	return issues, "", nil
}

func writeTree(appDir, tmp string) error {
	if err := os.WriteFile(filepath.Join(tmp, "tsconfig.json"), []byte(tsconfig), 0o644); err != nil {
		return err
	}
	typDir := filepath.Join(tmp, "types")
	if err := os.MkdirAll(typDir, 0o755); err != nil {
		return err
	}
	sdk := scaffold.SDKTypes + "\n" + ambientTypes
	if err := os.WriteFile(filepath.Join(typDir, "toolchain.d.ts"), []byte(sdk), 0o644); err != nil {
		return err
	}
	srcRoot := filepath.Join(appDir, "src")
	dstRoot := filepath.Join(tmp, "src")
	return filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dstRoot, rel), 0o755)
		}
		base := filepath.Base(path)
		if !isSource(base) || isExcludedTest(base) || base == "flutics-env.d.ts" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dstRoot, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
}

func isSource(name string) bool {
	ext := filepath.Ext(name)
	return ext == ".ts" || ext == ".tsx"
}

func isExcludedTest(name string) bool {
	return strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")
}

func resolveTSC(appDir, tmp string) (tsc []string, skipped string, err error) {
	cfg := filepath.Join(tmp, "tsconfig.json")
	args := []string{"--noEmit", "--pretty", "false", "-p", cfg}
	if path, ok, err := tscOnPath(appDir); err != nil {
		return nil, "", err
	} else if ok {
		return append([]string{path}, args...), "", nil
	}
	if path, ok, err := npxOnPath(appDir); err != nil {
		return nil, "", err
	} else if ok {
		return append([]string{path, "--yes", "--package", "typescript@" + typescriptVersion, "tsc"}, args...), "", nil
	}
	return nil, "typescript compiler not found (install Node or add tsc to PATH)", nil
}

func tscOnPath(appDir string) (path string, ok bool, err error) {
	p, err := exec.LookPath("tsc")
	if err != nil {
		return "", false, nil
	}
	abs, err := resolvePath(p)
	if err != nil {
		return "", false, err
	}
	if under(abs, appDir) {
		return "", false, nil
	}
	return abs, true, nil
}

func npxOnPath(appDir string) (path string, ok bool, err error) {
	p, err := exec.LookPath("npx")
	if err != nil {
		return "", false, nil
	}
	abs, err := resolvePath(p)
	if err != nil {
		return "", false, err
	}
	if under(abs, appDir) {
		return "", false, nil
	}
	return abs, true, nil
}

func resolvePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func under(path, root string) bool {
	path, _ = filepath.Abs(path)
	root, _ = filepath.Abs(root)
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func runTSC(ctx context.Context, args []string, tmp string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, args[0], args[1:]...)
	cmd.Dir = tmp
	out, err := cmd.CombinedOutput()
	if cctx.Err() != nil {
		return string(out), cctx.Err()
	}
	return string(out), err
}

func tscFailureReason(out string, runErr error) string {
	if errors.Is(runErr, context.DeadlineExceeded) {
		return "typescript check timed out"
	}
	if errors.Is(runErr, context.Canceled) {
		return "typescript check canceled"
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = stripTempPaths(line)
		if line != "" {
			return line
		}
	}
	if runErr != nil {
		return stripTempPaths(runErr.Error())
	}
	return "typescript compiler failed"
}

func stripTempPaths(s string) string {
	// Scrub /tmp/flutics-tsc-* prefixes from tsc/npx stderr.
	for {
		i := strings.Index(s, "/flutics-tsc-")
		if i < 0 {
			break
		}
		start := strings.LastIndex(s[:i], "/")
		if start < 0 {
			break
		}
		end := i + len("/flutics-tsc-")
		for end < len(s) && s[end] != '/' && s[end] != ' ' && s[end] != '\n' {
			end++
		}
		s = s[:start] + s[end:]
	}
	return strings.TrimSpace(s)
}

func keepDiagnostic(code, msg string) bool {
	// Erased react/antd module typings turn ConfigProvider props into unknown.
	if (code == "TS2339" || code == "TS2551") && strings.HasSuffix(strings.TrimSpace(msg), "on type 'unknown'.") {
		return false
	}
	if !allowedTS[code] {
		return false
	}
	if code == "TS2307" && relModRe.MatchString(msg) {
		return false
	}
	return true
}

func parseDiagnostics(out, tmp string) (issues []Issue, parsed int) {
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		m := diagRe.FindStringSubmatch(line)
		if len(m) != 6 {
			continue
		}
		parsed++
		if !keepDiagnostic(m[4], m[5]) {
			continue
		}
		file := m[1]
		if strings.HasPrefix(file, tmp) {
			rel, err := filepath.Rel(tmp, file)
			if err != nil {
				continue
			}
			file = rel
		}
		file = filepath.ToSlash(file)
		var ln, col int
		fmt.Sscanf(m[2], "%d", &ln)
		fmt.Sscanf(m[3], "%d", &col)
		issues = append(issues, Issue{
			File: file, Line: ln, Col: col, Code: m[4], Message: strings.TrimSpace(m[5]),
		})
	}
	return issues, parsed
}

// ManifestIssues converts diagnostics for validate/publish reports.
func ManifestIssues(issues []Issue) []manifest.Issue {
	out := make([]manifest.Issue, len(issues))
	for i, iss := range issues {
		out[i] = manifest.Issue{Path: iss.PathLineCol(), Message: iss.ManifestMessage()}
	}
	return out
}

// Apply runs Check when dir has a frontend and merges into rep (validate_manifest
// shape). fail marks type errors as errors and clears ok; otherwise warnings.
// Check failures become warnings and never return an error (publish must continue).
func Apply(ctx context.Context, dir string, rep map[string]any, fail bool) {
	if dir == "" || !HasFrontend(dir) {
		return
	}
	issues, skipped, err := Check(ctx, dir)
	if err != nil {
		appendWarn(rep, manifest.Issue{Message: "type check skipped: " + err.Error()})
		return
	}
	if skipped != "" {
		appendWarn(rep, manifest.Issue{Message: "type check skipped: " + skipped})
	}
	if len(issues) == 0 {
		return
	}
	mi := ManifestIssues(issues)
	if fail {
		appendErrAll(rep, mi)
		rep["ok"] = false
	} else {
		appendWarnAll(rep, mi)
	}
}

func appendErrAll(rep map[string]any, add []manifest.Issue) {
	if len(add) == 0 {
		return
	}
	cur, _ := rep["errors"].([]manifest.Issue)
	rep["errors"] = append(cur, add...)
}

func appendWarn(rep map[string]any, iss manifest.Issue) {
	cur, _ := rep["warnings"].([]manifest.Issue)
	rep["warnings"] = append(cur, iss)
}

func appendWarnAll(rep map[string]any, add []manifest.Issue) {
	if len(add) == 0 {
		return
	}
	cur, _ := rep["warnings"].([]manifest.Issue)
	rep["warnings"] = append(cur, add...)
}

// MergePublishValidation adds frontend warnings to a publish API result's
// validation.warnings (MCP publish_app).
func MergePublishValidation(res map[string]any, tc map[string]any) {
	if res == nil {
		return
	}
	val, ok := res["validation"].(map[string]any)
	if !ok {
		val = map[string]any{"ok": true, "errors": []manifest.Issue{}, "warnings": []manifest.Issue{}}
		res["validation"] = val
	}
	add, _ := tc["warnings"].([]manifest.Issue)
	if len(add) == 0 {
		return
	}
	cur, _ := val["warnings"].([]manifest.Issue)
	val["warnings"] = append(cur, add...)
}
