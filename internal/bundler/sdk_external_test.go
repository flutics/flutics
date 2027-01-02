package bundler_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/scaffold"
)

const sdkStubMarker = "FLUTICS_SDK_STUB_SHOULD_NOT_BUNDLE"

func TestBuildKeepsFluticsSDKExternalWithNodeModule(t *testing.T) {
	files, err := scaffold.Files("demo-app", "Demo", "")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	nm := filepath.Join(dir, "node_modules", "@flutics", "sdk")
	if err := os.MkdirAll(nm, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nm, "package.json"), []byte(`{"name":"@flutics/sdk","type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nm, "index.js"), []byte("export const x = "+sdkStubMarker+";"), 0o644); err != nil {
		t.Fatal(err)
	}

	bundle, err := bundler.Build(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(bundle)
	if strings.Contains(s, sdkStubMarker) {
		t.Fatal("bundle must not include node_modules @flutics/sdk")
	}
	if !strings.Contains(s, `@flutics/sdk`) {
		t.Fatal("bundle should still reference external @flutics/sdk import")
	}
}
