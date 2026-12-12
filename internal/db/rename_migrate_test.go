package db_test

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/testdb"
	"github.com/flutics/flutics/internal/testpg"
	"github.com/jackc/pgx/v5"
)

const legacyWSSlug = "rename-ws"

// Pre-rename (meadow) migrations 0001–0044 are a fixture: the commit they came
// from is not reachable from CI clones after the history rewrite.
const legacyMigrationsDir = "testdata/legacy_migrations"

// Applies the pre-rename (meadow) migrations from testdata into an empty database.
func migrateLegacyMeadow(t *testing.T, ctx context.Context, url string) *pgx.Conn {
	t.Helper()
	ents, err := os.ReadDir(legacyMigrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `create table if not exists public.meadow_schema_migrations (version text primary key, applied_at timestamptz not null default now())`); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		body, err := os.ReadFile(filepath.Join(legacyMigrationsDir, name))
		if err != nil {
			t.Fatal(err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			tx.Rollback(ctx)
			t.Fatalf("legacy migration %s: %v", name, err)
		}
		if _, err := tx.Exec(ctx, `insert into public.meadow_schema_migrations(version) values ($1) on conflict do nothing`, name); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	const defaultOrg = "00000000-0000-0000-0000-000000000001"
	if _, err := conn.Exec(ctx, `insert into meadow.orgs(id,slug,name) values ($1,'default','Default') on conflict (id) do nothing`, defaultOrg); err != nil {
		t.Fatal(err)
	}
	var wsID, appID string
	if err := conn.QueryRow(ctx, `insert into meadow.workspaces(org_id,slug,name) values ($1,$2,'Rename test') returning id`, defaultOrg, legacyWSSlug).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	appSlug := "rename-app"
	if err := conn.QueryRow(ctx, `insert into meadow.apps(workspace_id,slug,name,schema_name,content_path) values ($1,$2,'Rename','app_rename_test','/apps/rename') returning id`, wsID, appSlug).Scan(&appID); err != nil {
		t.Fatal(err)
	}
	markerYAML := "_mdwS_deadbeef0123456789012345678_"
	if _, err := conn.Exec(ctx, `insert into meadow.app_versions(app_id, version, manifest, manifest_yaml, bundle_key, bundle_sha256, toolchain)
		values ($1, '1', '{}', $2, '', '', '{}')`, appID, markerYAML); err != nil {
		t.Fatalf("marker row: %v", err)
	}
	var pre int
	if err := conn.QueryRow(ctx, `select count(*) from meadow.app_versions`).Scan(&pre); err != nil || pre == 0 {
		t.Fatalf("legacy app_versions before migrate: count=%d err=%v", pre, err)
	}
	return conn
}

func TestMigrateRenamesMeadowSchema(t *testing.T) {
	ctx := context.Background()
	admin := os.Getenv("FLUTICS_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	url := testpg.Create(t, admin, "rename")
	legacy := migrateLegacyMeadow(t, ctx, url)
	legacy.Close(ctx)

	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.app_versions`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("app_versions rows after migrate: count=%d err=%v", n, err)
	}
	var meadowExists, fluticsExists bool
	pool.QueryRow(ctx, `select exists(select 1 from pg_namespace where nspname='meadow')`).Scan(&meadowExists)
	pool.QueryRow(ctx, `select exists(select 1 from pg_namespace where nspname='flutics')`).Scan(&fluticsExists)
	if meadowExists || !fluticsExists {
		t.Fatalf("schema meadow=%v flutics=%v", meadowExists, fluticsExists)
	}
	var yaml string
	if err := pool.QueryRow(ctx, `select manifest_yaml from flutics.app_versions where manifest_yaml like '%_mdwS_%' or manifest_yaml like '%_fltS_%' limit 1`).Scan(&yaml); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(yaml, "_fltS_") || strings.Contains(yaml, "_mdwS_") {
		t.Fatalf("marker migration: %q", yaml)
	}
	var slug string
	if err := pool.QueryRow(ctx, `select slug from flutics.workspaces where slug=$1`, legacyWSSlug).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}
