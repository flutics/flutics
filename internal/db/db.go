// Package db opens the Postgres pool and applies embedded control-plane migrations.
package db

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/rds/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/org"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Advisory lock keys (pg_advisory_lock). One namespace for every Meadow lock.
const (
	LockMigrate       int64 = 727001 // schema migrations
	LockBootstrap     int64 = 727002 // built-in roles and seed data
	LockAuditPrune    int64 = 727003 // audit_events retention
	LockUploadCleanup int64 = 727004 // staged upload garbage collection
	LockDirectorySync int64 = 727005 // Google Workspace directory sync
	LockDeletedPurge  int64 = 727006 // hard-delete of archived app rows
	LockArchiveDDL    int64 = 727007 // archive metadata DDL for published apps
)

// Options tune the pool. Zero values keep defaults (MaxConns 20).
type Options struct {
	MaxConns int32
	MinConns int32
	// IAMAuth replaces the password with a short-lived RDS IAM token on every
	// new connection (default AWS credential chain; TLS is required by RDS).
	IAMAuth bool
	Region  string
	// Tracer records query spans; nil disables tracing (the default).
	Tracer pgx.QueryTracer
	// OrgIsolation sets meadow.org_id on pooled connections (migration 0045).
	OrgIsolation bool
	CellMode     bool
}

// Open connects to Postgres with default options and verifies the connection.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	return OpenWith(ctx, url, Options{OrgIsolation: true})
}

// OpenWith connects with explicit pool options. Any Postgres works, including
// RDS and Aurora; TLS is set with the URL (sslmode=require|verify-full, sslrootcert=…).
func OpenWith(ctx context.Context, url string, o Options) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = 20
	}
	if o.MaxConns > 0 {
		cfg.MaxConns = o.MaxConns
	}
	if o.MinConns > 0 && o.MinConns <= cfg.MaxConns {
		cfg.MinConns = o.MinConns
	}
	if o.Tracer != nil {
		cfg.ConnConfig.Tracer = o.Tracer
	}
	if o.IAMAuth {
		if o.Region == "" {
			return nil, errors.New("MEADOW_DB_IAM_AUTH needs a region (MEADOW_DB_REGION or AWS_REGION)")
		}
		if cfg.ConnConfig.TLSConfig == nil {
			return nil, errors.New("MEADOW_DB_IAM_AUTH needs TLS: add sslmode=require (or verify-full) to the database URL")
		}
		awsCfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(o.Region))
		if err != nil {
			return nil, fmt.Errorf("aws config for IAM auth: %w", err)
		}
		cfg.BeforeConnect = func(ctx context.Context, cc *pgx.ConnConfig) error {
			endpoint := net.JoinHostPort(cc.Host, fmt.Sprint(cc.Port))
			tok, err := auth.BuildAuthToken(ctx, endpoint, o.Region, cc.User, awsCfg.Credentials)
			if err != nil {
				return fmt.Errorf("rds iam token: %w", err)
			}
			cc.Password = tok
			return nil
		}
	}
	if o.OrgIsolation {
		OrgIsolation(cfg, o.CellMode)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	pingCtx := ctx
	if o.CellMode {
		pingCtx = org.WithSystem(ctx)
	}
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

// WithLock runs fn while holding a session advisory lock on one connection, so
// N instances starting at once take turns.
func WithLock(ctx context.Context, pool *pgxpool.Pool, key int64, fn func(conn *pgxpool.Conn) error) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, key); err != nil {
		return err
	}
	defer conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock($1)`, key)
	return fn(conn)
}

// TryWithLock runs fn when pg_try_advisory_lock succeeds; otherwise returns (false, nil).
func TryWithLock(ctx context.Context, pool *pgxpool.Pool, key int64, fn func(conn *pgxpool.Conn) error) (bool, error) {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var ok bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, key).Scan(&ok); err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	defer conn.Exec(context.WithoutCancel(ctx), `select pg_advisory_unlock($1)`, key)
	return true, fn(conn)
}

func migrationNames() ([]string, error) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Migrate applies pending embedded migrations under an advisory lock. Each
// migration runs in its own transaction; instances that start at the same time
// wait for the lock and then find nothing left to apply.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return WithLock(ctx, pool, LockMigrate, func(conn *pgxpool.Conn) error {
		if _, err := conn.Exec(ctx, `create table if not exists public.meadow_schema_migrations (version text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		names, err := migrationNames()
		if err != nil {
			return err
		}
		for _, name := range names {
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
				return fmt.Errorf("migration %s: %w", name, err)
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

// Pending returns embedded migrations not yet applied (readiness check).
func Pending(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]string, error) {
	names, err := migrationNames()
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `select version from public.meadow_schema_migrations`)
	if err != nil {
		return nil, err
	}
	applied := map[string]bool{}
	for rows.Next() {
		var v string
		rows.Scan(&v)
		applied[v] = true
	}
	rows.Close()
	out := []string{}
	for _, n := range names {
		if !applied[n] {
			out = append(out, n)
		}
	}
	return out, rows.Err()
}
