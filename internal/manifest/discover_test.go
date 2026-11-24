package manifest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverPath(t *testing.T) {
	dir := t.TempDir()
	_, err := DiscoverPath(dir)
	if err == nil {
		t.Fatal("expected error when no manifest")
	}
	meadow := filepath.Join(dir, FileMeadow)
	if err := os.WriteFile(meadow, []byte("slug: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := DiscoverPath(dir)
	if err != nil || p != meadow {
		t.Fatalf("got %q, %v", p, err)
	}
	flutics := filepath.Join(dir, FileFlutics)
	if err := os.WriteFile(flutics, []byte("slug: y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DiscoverPath(dir); err == nil {
		t.Fatal("expected error when both exist")
	}
}