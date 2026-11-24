package aio_test

import (
	"github.com/meadow-platform/meadow/internal/config"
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
	if config.Env("AIO_PG_AUTH_TEST", "") == "0" {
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

func TestAioPsqlAdminUsesPgdataSocket(t *testing.T) {
	requireInitdb(t)
	root := aioDir()
	pgdata := t.TempDir()
	port := 56000 + int(time.Now().UnixNano()%3000)
	init := exec.Command("initdb", "-D", pgdata, "--encoding=UTF8", "--locale=C", "--auth-local=peer", "--auth-host=scram-sha-256")
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v\n%s", err, out)
	}
	conf, _ := os.OpenFile(filepath.Join(pgdata, "postgresql.conf"), os.O_APPEND|os.O_WRONLY, 0)
	conf.Write([]byte(fmt.Sprintf("listen_addresses = '127.0.0.1'\nunix_socket_directories = '%s'\nport = %d\n", pgdata, port)))
	conf.Close()
	start := exec.Command("pg_ctl", "-D", pgdata, "-w", "-l", filepath.Join(pgdata, "log"), "start")
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("pg_ctl start: %v\n%s", err, out)
	}
	defer exec.Command("pg_ctl", "-D", pgdata, "-m", "fast", "-w", "stop").Run()

	cmd := exec.Command("sh", "-c", `. ./pg_auth.sh
aio_psql_admin -Atqc "SELECT 1"`)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PGDATA="+pgdata, fmt.Sprintf("PGPORT=%d", port))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if string(out) != "1\n" {
		t.Fatalf("unexpected: %q", out)
	}
}

func buildMeadowServer(t *testing.T) string {
	root := filepath.Join(aioDir(), "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		root = "."
	}
	bin := filepath.Join("/var/tmp", fmt.Sprintf("meadow-server-entry-%d", time.Now().UnixNano()))
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/meadow-server")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build meadow-server: %v\n%s", err, out)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func webDistDir(t *testing.T) string {
	root := filepath.Join(aioDir(), "..", "..")
	dist := filepath.Join(root, "web", "dist")
	if _, err := os.Stat(dist); err != nil {
		t.Skip("web/dist missing (run npm run build in web/)")
	}
	return dist
}

func runEntrypointScript(t *testing.T, mode string) {
	if config.Env("AIO_ENTRYPOINT_TEST", "") == "0" {
		t.Skip("MEADOW_AIO_ENTRYPOINT_TEST=0")
	}
	if os.Geteuid() != 0 {
		t.Skip("entrypoint integration test requires root (useradd/chown)")
	}
	requireInitdb(t)
	root := aioDir()
	script := filepath.Join(root, "test_entrypoint.sh")
	data := filepath.Join(os.TempDir(), fmt.Sprintf("meadow-aio-entry-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(data)
	port := 57000 + int(time.Now().UnixNano()%2000)
	cmd := exec.Command("sh", script, mode, data)
	cmd.Dir = root
	cmd.Env = append(os.Environ(),
		"MEADOW_SERVER_BIN="+buildMeadowServer(t),
		"MEADOW_WEB_DIR="+webDistDir(t),
		fmt.Sprintf("MEADOW_TEST_PORT=%d", port),
		fmt.Sprintf("MEADOW_TEST_CONTENT_PORT=%d", port+1),
		fmt.Sprintf("MEADOW_AIO_PG_PORT=%d", port+100),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", mode, err, out)
	}
}

func TestEntrypointFreshDataDir(t *testing.T) {
	runEntrypointScript(t, "fresh")
}

func TestEntrypointLegacyUpgrade(t *testing.T) {
	runEntrypointScript(t, "legacy")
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
