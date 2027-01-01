package cgroup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadUintMemoryMax(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "memory.max")
	if err := os.WriteFile(path, []byte("1048576\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v, ok := readUint(path)
	if !ok || v != 1<<20 {
		t.Fatalf("got %v %v", v, ok)
	}
}