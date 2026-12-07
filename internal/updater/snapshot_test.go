package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/testdb"
)

func TestFormatPgDumpMessageRLS(t *testing.T) {
	stderr := "pg_dump: error: query failed: ERROR: query would be affected by row-level security policy for table \"items\""
	msg := formatPgDumpMessage([]byte(stderr))
	if !strings.Contains(strings.ToLower(msg), "row-level security") {
		t.Fatalf("%q", msg)
	}
}

func TestFormatPgDumpMessageRedactsURL(t *testing.T) {
	msg := formatPgDumpMessage([]byte("pg_dump: error: connection failed: postgres://flutics:secret@db:5432/flutics"))
	if strings.Contains(msg, "secret") || strings.Contains(msg, "flutics:secret") {
		t.Fatalf("leaked credentials: %q", msg)
	}
	if !strings.Contains(msg, "error") {
		t.Fatalf("expected error text: %q", msg)
	}
}

func TestPgDumpFailureCoreError(t *testing.T) {
	err := pgDumpFailure([]byte("pg_dump: error: query failed: ERROR: permission denied"))
	e, ok := core.AsError(err)
	if !ok || e.Status != 500 || e.Msg == "" {
		t.Fatalf("%v", err)
	}
}

// skipUnlessBypassRLS skips tests that dump FORCE RLS tables with the test admin role,
// which pg_dump can only read in full as a superuser or a BYPASSRLS role.
func skipUnlessBypassRLS(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(context.Background(), `select rolsuper or rolbypassrls from pg_roles where rolname = current_user`).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Skip("test admin role is neither superuser nor BYPASSRLS; pg_dump cannot read FORCE RLS tables")
	}
}

func TestSnapshotDBForceRLSFullDump(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "updater_snapshot_rls")
	skipUnlessBypassRLS(t, pool)
	ctx := context.Background()
	adminURL := testdb.TestDatabaseURL()
	if adminURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	sum := sha256.Sum256([]byte(t.Name()))
	runtimeRole := "msnap_" + hex.EncodeToString(sum[:6])
	pool.Exec(ctx, `drop schema if exists snap_rls cascade`)
	pool.Exec(ctx, `drop owned by `+runtimeRole+` cascade`)
	pool.Exec(ctx, `drop role if exists `+runtimeRole)
	if _, err := pool.Exec(ctx, `create role `+runtimeRole+` login password 'snap' nocreatedb`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		pool.Exec(ctx, `drop schema if exists snap_rls cascade`)
		pool.Exec(ctx, `drop owned by `+runtimeRole+` cascade`)
		pool.Exec(ctx, `drop role if exists `+runtimeRole)
	}()
	if _, err := pool.Exec(ctx, `
		create schema snap_rls;
		create table snap_rls.items (id serial primary key, secret text not null);
		alter table snap_rls.items enable row level security;
		alter table snap_rls.items force row level security;
		create policy deny_all on snap_rls.items for all using (false) with check (false);
		insert into snap_rls.items (secret) values ('rls-secret-token');
		grant usage on schema snap_rls to `+runtimeRole+`;
		grant select on all tables in schema snap_rls to `+runtimeRole+`;
		alter table snap_rls.items owner to `+runtimeRole+`;
	`); err != nil {
		t.Fatal(err)
	}
	dbName := pool.Config().ConnConfig.Database
	host := pool.Config().ConnConfig.Host
	if host == "" {
		host = "localhost"
	}
	port := pool.Config().ConnConfig.Port
	runtimeURL := fmt.Sprintf("postgres://%s:snap@%s:%d/%s?sslmode=disable", runtimeRole, host, port, dbName)
	cfg.DatabaseURL = runtimeURL
	cfg.BackupDatabaseURL = replaceTestDB(adminURL, dbName)
	cfg.DataDir = t.TempDir()
	svc := &core.Service{Cfg: cfg}
	u := New(svc, nil)

	path, err := u.snapshotDB(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("pg_restore", "-a", "-n", "snap_rls", "-t", "items", "-f", "-", path).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_restore data: %v %s", err, out)
	}
	if !strings.Contains(string(out), "rls-secret-token") {
		t.Fatalf("dump missing row protected by FORCE RLS: %s", out)
	}
}

func TestSnapshotDBUsesBackupURL(t *testing.T) {
	dir := t.TempDir()
	got := filepath.Join(dir, "seen.txt")
	script := filepath.Join(dir, "pg_dump")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$1\" >> "+got+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load()
	cfg.DataDir = t.TempDir()
	cfg.DatabaseURL = "postgres://runtime/db"
	cfg.BackupDatabaseURL = "postgres://backup/db"
	u := New(&core.Service{Cfg: cfg}, nil)
	u.PGDumpPath = script
	if _, err := u.snapshotDB(context.Background()); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(got)
	if !strings.Contains(string(body), "postgres://backup/db") {
		t.Fatalf("pg_dump dbname: %q", body)
	}
}

func TestSnapshotIntegrationPgRestoreList(t *testing.T) {
	if _, err := exec.LookPath("pg_restore"); err != nil {
		t.Skip("pg_restore not installed")
	}
	pool, cfg, _ := testdb.Open(t, "updater_snapshot_list")
	skipUnlessBypassRLS(t, pool)
	ctx := context.Background()
	adminURL := testdb.TestDatabaseURL()
	if adminURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	cfg.BackupDatabaseURL = replaceTestDB(adminURL, pool.Config().ConnConfig.Database)
	cfg.DatabaseURL = cfg.BackupDatabaseURL
	cfg.DataDir = t.TempDir()
	path, err := New(&core.Service{Cfg: cfg}, nil).snapshotDB(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("pg_restore", "-l", path).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_restore -l: %v %s", err, out)
	}
}

func replaceTestDB(url, name string) string {
	q := ""
	if i := strings.Index(url, "?"); i >= 0 {
		url, q = url[:i], url[i:]
	}
	i := strings.LastIndex(url, "/")
	return url[:i+1] + name + q
}
