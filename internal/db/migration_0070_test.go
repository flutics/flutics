package db

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/testpg"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func trgmIndexes(t *testing.T, ctx context.Context, q func(context.Context, string, ...any) pgx.Row) (idx, ext int) {
	t.Helper()
	if err := q(ctx, `select count(*) from pg_indexes where schemaname='flutics' and indexname in ('events_payload_trgm','events_actor_trgm')`).Scan(&idx); err != nil {
		t.Fatal(err)
	}
	if err := q(ctx, `select count(*) from pg_extension where extname='pg_trgm'`).Scan(&ext); err != nil {
		t.Fatal(err)
	}
	return
}

// 0070 creates pg_trgm and the indexes when allowed, and degrades to a warning
// (no indexes, no error) when the role cannot create the extension.
func TestMigration0070TrigramOptional(t *testing.T) {
	ctx := context.Background()
	admin := testAdminURL(t)
	url := testpg.Create(t, admin, "flutics_test_mig_0070")
	pool, err := OpenWith(ctx, url, Options{MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := migrateThrough(ctx, pool, "0069_hot_path_indexes.sql"); err != nil {
		t.Fatal(err)
	}
	body, err := migrationsFS.ReadFile("migrations/0070_events_search_indexes.sql")
	if err != nil {
		t.Fatal(err)
	}

	var ver int
	if err := pool.QueryRow(ctx, `select current_setting('server_version_num')::int`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver < 160000 {
		t.Skip("grant ... with set true needs Postgres 16")
	}
	// Denied: a role without CREATE on the database, extension not installed.
	rb := make([]byte, 8)
	if _, err := rand.Read(rb); err != nil {
		t.Fatal(err)
	}
	trgmDeniedRole := "trgm_denied_" + hex.EncodeToString(rb)
	t.Cleanup(func() {
		if _, err := pool.Exec(ctx, `drop owned by `+trgmDeniedRole+`; drop role if exists `+trgmDeniedRole); err != nil {
			t.Errorf("drop role %s: %v", trgmDeniedRole, err)
		}
	})
	if _, err := pool.Exec(ctx, `drop role if exists `+trgmDeniedRole+`; create role `+trgmDeniedRole+` nologin; grant `+trgmDeniedRole+` to current_user with set true; revoke create on database `+pgx.Identifier{pool.Config().ConnConfig.Database}.Sanitize()+` from public`); err != nil {
		t.Fatal(err)
	}
	var warned string
	cc, err := pgx.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cc.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) { warned += n.Message }
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `set local role `+trgmDeniedRole); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(body)); err != nil {
		t.Fatalf("migration must not fail without CREATE EXTENSION: %v", err)
	}
	if !strings.Contains(warned, "pg_trgm unavailable") {
		t.Errorf("expected a warning, got %q", warned)
	}
	tx.Rollback(ctx)
	if idx, ext := trgmIndexes(t, ctx, conn.QueryRow); idx != 0 || ext != 0 {
		t.Errorf("denied path: indexes=%d ext=%d, want 0/0", idx, ext)
	}

	// Allowed: the full migration run creates the extension and both indexes.
	if err := migrateThrough(ctx, pool, "0070_events_search_indexes.sql"); err != nil {
		t.Fatal(err)
	}
	if idx, ext := trgmIndexes(t, ctx, pool.QueryRow); idx != 2 || ext != 1 {
		t.Errorf("allowed path: indexes=%d ext=%d, want 2/1", idx, ext)
	}
}
