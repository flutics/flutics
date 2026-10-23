package aio_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func aioDir() string {
	_, file, _, ok := runtime.Caller(0)
	if ok {
		return filepath.Dir(file)
	}
	return "deploy/aio"
}

func ensurePgToolsInPath() {
	for _, ver := range []string{"17", "16", "15"} {
		dir := filepath.Join("/usr/lib/postgresql", ver, "bin")
		if _, err := os.Stat(filepath.Join(dir, "initdb")); err == nil {
			os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			return
		}
	}
}

func requireInitdb(t *testing.T) {
	if os.Getenv("MEADOW_AIO_PG_AUTH_TEST") == "0" {
		t.Skip("MEADOW_AIO_PG_AUTH_TEST=0")
	}
	ensurePgToolsInPath()
	if _, err := exec.LookPath("initdb"); err != nil {
		t.Skip("initdb not installed")
	}
	for _, bin := range []string{"postgres", "pg_dump", "psql"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " not installed")
		}
	}
}

func runAuthTestScript(t *testing.T, mode string) {
	requireInitdb(t)
	root := aioDir()
	script := filepath.Join(root, "test_pg_auth.sh")
	pgdata := t.TempDir()
	port := 55000 + int(time.Now().UnixNano()%4000)
	cmd := exec.Command("sh", script, mode, pgdata)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), fmt.Sprintf("MEADOW_AIO_PG_PORT=%d", port))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", mode, err, out)
	}
}

func TestPgAuthFreshDataDir(t *testing.T) {
	runAuthTestScript(t, "fresh")
}

func TestPgAuthLegacyUpgrade(t *testing.T) {
	runAuthTestScript(t, "legacy")
}

func TestPgHbaHardenIdempotent(t *testing.T) {
	root := aioDir()
	pgdata := t.TempDir()
	hba := filepath.Join(pgdata, "pg_hba.conf")
	os.WriteFile(hba, []byte("host all all 127.0.0.1/32 trust\n"), 0o600)
	cmd := exec.Command("sh", "-c", `
		set -eu
		. ./pg_auth.sh
		aio_pg_hba_harden && echo changed || echo unchanged
		aio_pg_hba_harden && echo changed2 || echo unchanged2
		grep -q meadow-aio-pg-auth-v1 "$PGDATA/pg_hba.conf"
		! grep -E '[[:space:]]trust[[:space:]]*$' "$PGDATA/pg_hba.conf"
	`)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PGDATA="+pgdata)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	body := string(out)
	if body != "changed\nunchanged2\n" {
		t.Fatalf("unexpected output: %q", body)
	}
}
