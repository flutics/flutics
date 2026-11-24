package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigDirOrder(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("FLUTICS_CONFIG_DIR", "")
	t.Setenv("MEADOW_CONFIG_DIR", "")

	legacy := filepath.Join(root, "meadow")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyFile := filepath.Join(legacy, "config.json")
	if err := os.WriteFile(legacyFile, []byte(`{"url":"http://legacy"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := configReadPath(); p != legacyFile {
		t.Fatalf("read path = %q; want legacy %q", p, legacyFile)
	}
	flutics := filepath.Join(root, "flutics")
	_ = os.MkdirAll(flutics, 0o700)
	fluticsFile := filepath.Join(flutics, "config.json")
	_ = os.WriteFile(fluticsFile, []byte(`{"url":"http://flutics"}`), 0o600)
	if p := configReadPath(); p != fluticsFile {
		t.Fatalf("read path = %q; want flutics %q", p, fluticsFile)
	}
	if w := configWritePath(); w != fluticsFile {
		t.Fatalf("write path = %q; want %q", w, fluticsFile)
	}
}