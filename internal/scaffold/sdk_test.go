package scaffold_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/flutics/flutics/internal/scaffold"
)

var (
	dtsValueExportRe = regexp.MustCompile(`^export (?:function|class|const) ([A-Za-z_$][\w$]*)`)
	jsExportRe       = regexp.MustCompile(`(?m)^exports\.([A-Za-z_$][\w$]*) = `)
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..")
}

func TestSDKValueExportsAligned(t *testing.T) {
	root := repoRoot(t)
	sdkNames := sdkJSValueExports(t, filepath.Join(root, "web", "toolchain", "sdk.js"))
	dtsNames := dtsValueExports(t, filepath.Join(root, "internal", "scaffold", "sdk.d.ts"))
	stubNames := indexJSImportNames(t, filepath.Join(root, "packaging", "npm", "sdk", "index.js"))

	for _, set := range []struct {
		name string
		got  map[string]bool
	}{
		{"sdk.d.ts", dtsNames},
		{"packaging/npm/sdk/index.js", stubNames},
	} {
		for n := range sdkNames {
			if !set.got[n] {
				t.Fatalf("%s missing export %q (present in sdk.js)", set.name, n)
			}
		}
		for n := range set.got {
			if !sdkNames[n] {
				t.Fatalf("sdk.js missing export %q (present in %s)", n, set.name)
			}
		}
	}
}

func sdkJSValueExports(t *testing.T, sdkPath string) map[string]bool {
	t.Helper()
	res := api.Build(api.BuildOptions{
		EntryPoints: []string{sdkPath},
		Bundle:      true,
		Write:       false,
		Format:      api.FormatESModule,
		Platform:    api.PlatformBrowser,
		External:    []string{"react", "react/jsx-runtime", "react-dom", "react-dom/client", "antd", "@ant-design/icons", "dayjs", "i18next", "react-i18next"},
		Metafile:    true,
		LogLevel:    api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		t.Fatalf("esbuild sdk.js: %v", res.Errors)
	}
	var meta struct {
		Outputs map[string]struct {
			Exports []string `json:"exports"`
		} `json:"outputs"`
	}
	if err := json.Unmarshal([]byte(res.Metafile), &meta); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool)
	for _, o := range meta.Outputs {
		for _, e := range o.Exports {
			out[e] = true
		}
	}
	if len(out) == 0 {
		t.Fatal("no exports in esbuild metafile for sdk.js")
	}
	return out
}

func dtsValueExports(t *testing.T, path string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool)
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if m := dtsValueExportRe.FindStringSubmatch(line); m != nil {
			out[m[1]] = true
		}
		if strings.HasPrefix(line, "export default") {
			out["default"] = true
		}
	}
	return out
}

func indexJSImportNames(t *testing.T, path string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool)
	for _, m := range jsExportRe.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
	}
	return out
}

func TestInitFluticsEnvDTS(t *testing.T) {
	files, err := scaffold.Files("demo-app", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	got := files["src/flutics-env.d.ts"]
	if got != scaffold.SDKTypes {
		t.Fatalf("flutics-env.d.ts changed (%d bytes, want %d)", len(got), len(scaffold.SDKTypes))
	}
	if !strings.HasPrefix(got, "declare module '@flutics/sdk' {\n  ") || !strings.HasSuffix(got, "export default flutics;\n}\n") {
		t.Fatalf("bad module wrapper: %q … %q", got[:40], got[len(got)-40:])
	}
}

func TestNpmSDKPack(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash missing")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm missing")
	}
	root := repoRoot(t)
	out := t.TempDir()
	empty := t.TempDir()
	cmd := exec.Command("bash", filepath.Join(root, "packaging", "npm", "build.sh"), "9.9.9-test", empty, out)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build.sh: %v\n%s", err, stderr.Bytes())
	}
	listPath := filepath.Join(out, "npm-packages.txt")
	list, err := os.ReadFile(listPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(list)), "\n")
	if len(lines) == 0 {
		t.Fatal("empty npm-packages.txt")
	}
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "@flutics/sdk ") {
		t.Fatalf("last npm-packages line %q, want @flutics/sdk", last)
	}
	tgz := strings.TrimPrefix(last, "@flutics/sdk ")
	embedWant, err := os.ReadFile(filepath.Join(root, "internal", "scaffold", "sdk.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	readTgz(t, tgz, embedWant)
	pkgJSON, err := os.ReadFile(filepath.Join(root, "packaging", "npm", "sdk", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pkgJSON), `"dependencies"`) || strings.Contains(string(pkgJSON), `"peerDependencies"`) || strings.Contains(string(pkgJSON), `"scripts"`) {
		t.Fatal("sdk package.json must not list dependencies, peerDependencies, or scripts")
	}
}

func readTgz(t *testing.T, path string, wantDTS []byte) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	var seenDTS, seenLicense, seenREADME bool
	var pkgVersion string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch filepath.Base(h.Name) {
		case "index.d.ts":
			seenDTS = true
			b, _ := io.ReadAll(tr)
			if !bytes.Equal(b, wantDTS) {
				t.Fatal("index.d.ts in tarball != embedded sdk.d.ts")
			}
		case "LICENSE":
			seenLicense = true
		case "README.md":
			seenREADME = true
		case "package.json":
			b, _ := io.ReadAll(tr)
			if !strings.Contains(string(b), `"version": "9.9.9-test"`) {
				t.Fatalf("package.json version not stamped: %s", b)
			}
			pkgVersion = "ok"
		}
	}
	if !seenDTS || !seenLicense || !seenREADME || pkgVersion == "" {
		t.Fatalf("tarball contents: dts=%v license=%v readme=%v pkg=%v", seenDTS, seenLicense, seenREADME, pkgVersion != "")
	}
}

func TestSDKDTSNoDeclareModule(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "scaffold", "sdk.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "declare module") {
		t.Fatal("sdk.d.ts must not wrap declare module")
	}
	if !strings.Contains(string(b), "declare const flutics") {
		t.Fatal("sdk.d.ts missing declare const flutics")
	}
}
