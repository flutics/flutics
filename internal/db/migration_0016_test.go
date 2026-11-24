package db

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Applies embedded migrations through lastName (inclusive), in filename order.
func migrateThrough(ctx context.Context, pool *pgxpool.Pool, lastName string) error {
	return WithLock(ctx, pool, LockMigrate, func(conn *pgxpool.Conn) error {
		if _, err := conn.Exec(ctx, `create table if not exists public.meadow_schema_migrations (version text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		names, err := migrationNames()
		if err != nil {
			return err
		}
		for _, name := range names {
			if name > lastName {
				break
			}
			var exists bool
			if err := conn.QueryRow(ctx, `select exists(select 1 from public.meadow_schema_migrations where version=$1)`, name).Scan(&exists); err != nil {
				return err
			}
			if exists {
				continue
			}
			body, err := migrationsFS.ReadFile("migrations/" + name)
			if err != nil {
				return err
			}
			tx, err := conn.Begin(ctx)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				tx.Rollback(ctx)
				return err
			}
			if _, err := tx.Exec(ctx, `insert into public.meadow_schema_migrations(version) values ($1)`, name); err != nil {
				tx.Rollback(ctx)
				return err
			}
			if err := tx.Commit(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func applyOneMigration(ctx context.Context, pool *pgxpool.Pool, name string) error {
	return WithLock(ctx, pool, LockMigrate, func(conn *pgxpool.Conn) error {
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if _, err := tx.Exec(ctx, `insert into public.meadow_schema_migrations(version) values ($1)`, name); err != nil {
			tx.Rollback(ctx)
			return err
		}
		return tx.Commit(ctx)
	})
}

func TestMigration0016LegacyActorKindBackfill(t *testing.T) {
	ctx := context.Background()
	admin := config.Env("TEST_DATABASE_URL", "")
	if admin == "" {
		admin = "postgres://meadow:meadow@localhost:5432/postgres?sslmode=disable"
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Skipf("postgres not available: %v", err)
	}
	dbName := "meadow_test_mig_0016"
	conn.Exec(ctx, `drop database if exists `+dbName+` with (force)`)
	if _, err := conn.Exec(ctx, `create database `+dbName); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)

	i := strings.LastIndex(strings.Split(admin, "?")[0], "/")
	url := admin[:i+1] + dbName
	if q := strings.Index(admin, "?"); q >= 0 {
		url += admin[q:]
	}
	pool, err := OpenWith(ctx, url, Options{MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	if err := migrateThrough(ctx, pool, "0015_upload_chunks.sql"); err != nil {
		t.Fatal(err)
	}

	var userID string
	if err := pool.QueryRow(ctx, `select gen_random_uuid()::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	rows := []struct {
		meta     string
		actorID  *string
		wantKind string
	}{
		{`{"actor_kind":"internal"}`, &userID, "user"},
		{`{"actor_kind":"mcp"}`, &userID, "mcp"},
		{`{"actor_kind":"legacy-token"}`, &userID, "user"},
		{`{}`, nil, "service"},
		{`null`, &userID, "user"},
	}
	for _, r := range rows {
		meta := r.meta
		if meta == "null" {
			meta = "null"
		}
		var actorArg any
		if r.actorID != nil {
			actorArg = *r.actorID
		}
		if meta == "null" {
			if _, err := pool.Exec(ctx, `insert into meadow.audit_log(action, target, actor_id, meta) values ('test', $1, $2, null)`, r.wantKind, actorArg); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := pool.Exec(ctx, `insert into meadow.audit_log(action, target, actor_id, meta) values ('test', $1, $2, $3::jsonb)`, r.wantKind, actorArg, meta); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := applyOneMigration(ctx, pool, "0016_audit_events.sql"); err != nil {
		t.Fatalf("0016 failed: %v", err)
	}

	for _, r := range rows {
		var kind string
		if err := pool.QueryRow(ctx, `select actor_kind from meadow.audit_events where target_id = $1`, r.wantKind).Scan(&kind); err != nil {
			t.Fatal(err)
		}
		if kind != r.wantKind {
			t.Fatalf("target %q: got actor_kind %q", r.wantKind, kind)
		}
	}
}
