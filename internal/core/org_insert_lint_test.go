package core

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOrgScopedInsertsDeclareOrgID(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	cmd := exec.Command(filepath.Join(root, "scripts", "audit-org-inserts.sh"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("audit-org-inserts.sh:\n%s", out)
	}
}
