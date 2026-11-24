// Command meadow-cloud is the Meadow product API: anonymous telemetry collection
// and the public release endpoint. It runs its own Postgres schema (cloud.*)
// and is not required to serve a Meadow installation.
package cloudcmd

import (
	"bytes"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/ratelimit"
	"github.com/meadow-platform/meadow/internal/telemetry/schema"
	"github.com/meadow-platform/meadow/internal/version"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Run starts meadow-cloud / flutics-cloud.
func Run(invoke string, args []string) int {
	fs := flag.NewFlagSet(invoke, flag.ExitOnError)
	showVersion := fs.Bool("version", false, "print the version and exit")
	_ = fs.Parse(args[1:])
	if *showVersion {
		if strings.HasPrefix(invoke, "flutics") {
			fmt.Println("flutics", version.Version)
		} else {
			fmt.Println(version.Version)
		}
		return 0
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		return 1
	}
	return 0
}

type cloud struct {
	db      *pgxpool.Pool
	log     *slog.Logger
	admin   string
	proxies []netip.Prefix
	rl      *ratelimit.Postgres
}

func run(log *slog.Logger) error {
	url := env("MEADOW_CLOUD_DATABASE_URL", env("DATABASE_URL", "postgres://meadow:meadow@localhost:5432/meadow_cloud?sslmode=disable"))
	addr := env("MEADOW_CLOUD_ADDR", ":8090")
	admin := env("MEADOW_CLOUD_ADMIN_TOKEN", "")
	proxies, _ := config.ParseCIDRs(os.Getenv("MEADOW_TRUSTED_PROXIES"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p, err := db.OpenWith(ctx, url, db.Options{MaxConns: 10})
	if err != nil {
		return err
	}
	defer p.Close()
	if err := migrate(ctx, p); err != nil {
		return err
	}
	if v := os.Getenv("MEADOW_CLOUD_LATEST_VERSION"); v != "" {
		if err := setLatest(ctx, p, v, os.Getenv("MEADOW_CLOUD_CHANGELOG_URL"), os.Getenv("MEADOW_CLOUD_RELEASE_NOTES")); err != nil {
			return err
		}
	}
	c := &cloud{db: p, log: log, admin: admin, proxies: proxies, rl: &ratelimit.Postgres{DB: p, Table: "cloud.rate_limits"}}
	srv := &http.Server{Addr: addr, Handler: c.handler(), ReadHeaderTimeout: 5 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("meadow-cloud is running", "addr", addr, "version", version.Version)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(sctx)
}

func (c *cloud) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := c.db.Ping(r.Context()); err != nil {
			http.Error(w, "db unavailable", 503)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /v1/telemetry/ping", c.ping)
	mux.HandleFunc("GET /v1/releases/latest", c.latest)
	mux.HandleFunc("GET /v1/admin/stats", c.stats)
	return mux
}

// setLatest records a release and marks it as the latest.
func setLatest(ctx context.Context, p *pgxpool.Pool, v, changelog, notes string) error {
	tx, err := p.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tx.Exec(ctx, `update cloud.releases set latest = false where latest and version <> $1`, v)
	if _, err := tx.Exec(ctx, `insert into cloud.releases(version, changelog_url, notes, latest) values ($1,$2,$3,true)
		on conflict (version) do update set changelog_url = excluded.changelog_url, notes = excluded.notes, latest = true`, v, changelog, notes); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return db.WithLock(ctx, pool, 727101, func(conn *pgxpool.Conn) error {
		if _, err := conn.Exec(ctx, `create table if not exists public.meadow_cloud_migrations (version text primary key, applied_at timestamptz not null default now())`); err != nil {
			return err
		}
		entries, err := migrationsFS.ReadDir("migrations")
		if err != nil {
			return err
		}
		names := []string{}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".sql") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			var exists bool
			conn.QueryRow(ctx, `select exists(select 1 from public.meadow_cloud_migrations where version=$1)`, name).Scan(&exists)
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
			tx.Exec(ctx, `insert into public.meadow_cloud_migrations(version) values ($1)`, name)
			if err := tx.Commit(ctx); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *cloud) ping(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r, c.proxies)
	body, err := ioReadLimit(r.Body, 1<<16)
	if err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid body"})
		return
	}
	var p schema.Ping
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields() // a field outside the documented schema is refused, never stored
	if err := dec.Decode(&p); err != nil {
		writeJSON(w, 400, map[string]any{"error": "invalid JSON"})
		return
	}
	if err := p.Validate(); err != nil {
		writeJSON(w, 400, map[string]any{"error": err.Error()})
		return
	}
	ctx := r.Context()
	if ok, err := c.rl.Allow(ctx, "ip:"+ip, 60, time.Hour); err != nil || !ok {
		writeJSON(w, 429, map[string]any{"error": "too many requests"})
		return
	}
	if ok, err := c.rl.Allow(ctx, "inst:"+p.InstallationID, 4, time.Hour); err != nil || !ok {
		writeJSON(w, 429, map[string]any{"error": "too many requests from this installation"})
		return
	}
	_, err = c.db.Exec(ctx, `insert into cloud.installations(installation_id, version, go_version, os, arch, container, instances, storage, rate_limit, events, postgres,
		workspaces, users, apps, published_apps, queries_24h, actions_24h, feature_sso, feature_scim, feature_snowflake, last_payload, ping_count)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,1)
		on conflict (installation_id) do update set last_seen_at = now(), version = excluded.version, go_version = excluded.go_version, os = excluded.os, arch = excluded.arch,
		container = excluded.container, instances = excluded.instances, storage = excluded.storage, rate_limit = excluded.rate_limit, events = excluded.events, postgres = excluded.postgres,
		workspaces = excluded.workspaces, users = excluded.users, apps = excluded.apps, published_apps = excluded.published_apps, queries_24h = excluded.queries_24h, actions_24h = excluded.actions_24h,
		feature_sso = excluded.feature_sso, feature_scim = excluded.feature_scim, feature_snowflake = excluded.feature_snowflake, last_payload = excluded.last_payload, ping_count = cloud.installations.ping_count + 1`,
		p.InstallationID, p.Version, p.GoVersion, p.OS, p.Arch, p.Deployment.Container, p.Deployment.Instances, p.Deployment.Storage, p.Deployment.RateLimit, p.Deployment.Events, p.Deployment.Postgres,
		p.Counts.Workspaces, p.Counts.Users, p.Counts.Apps, p.Counts.PublishedApps, p.Counts.Queries24h, p.Counts.Actions24h, p.Features.SSO, p.Features.SCIM, p.Features.Snowflake, body)
	if err != nil {
		c.log.Error("store installation", "err", err)
		writeJSON(w, 500, map[string]any{"error": "internal error"})
		return
	}
	// The client address is used for rate limiting only and never stored.
	c.db.Exec(ctx, `insert into cloud.pings(installation_id, schema, version, payload) values ($1,$2,$3,$4)`,
		p.InstallationID, p.Schema, p.Version, body)
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (c *cloud) latest(w http.ResponseWriter, r *http.Request) {
	var v, url, notes string
	var at time.Time
	err := c.db.QueryRow(r.Context(), `select version, changelog_url, notes, published_at from cloud.releases where latest order by published_at desc limit 1`).Scan(&v, &url, &notes, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, 200, map[string]any{"version": version.Version, "changelog_url": "https://github.com/meadow-platform/meadow/releases", "notes": ""})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "internal error"})
		return
	}
	writeJSON(w, 200, map[string]any{"version": v, "changelog_url": url, "notes": notes, "published_at": at})
}

func (c *cloud) stats(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if c.admin == "" || tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(c.admin)) != 1 {
		writeJSON(w, 401, map[string]any{"error": "unauthorized"})
		return
	}
	ctx := r.Context()
	var installs, d7, d30 int
	c.db.QueryRow(ctx, `select count(*), count(*) filter (where last_seen_at > now() - interval '7 days'), count(*) filter (where last_seen_at > now() - interval '30 days') from cloud.installations`).Scan(&installs, &d7, &d30)
	rows, err := c.db.Query(ctx, `select version, count(*) from cloud.installations where last_seen_at > now() - interval '30 days' group by 1 order by 2 desc`)
	if err != nil {
		writeJSON(w, 500, map[string]any{"error": "internal error"})
		return
	}
	versions := []map[string]any{}
	for rows.Next() {
		var v string
		var n int
		rows.Scan(&v, &n)
		versions = append(versions, map[string]any{"version": v, "n": n})
	}
	rows.Close()
	writeJSON(w, 200, map[string]any{"installs": installs, "active_7d": d7, "active_30d": d30, "versions": versions})
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func clientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || len(trusted) == 0 {
		return host
	}
	ok := false
	for _, p := range trusted {
		if p.Contains(peer.Unmap()) {
			ok = true
		}
	}
	if !ok {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if i := strings.Index(xff, ","); i >= 0 {
		xff = xff[:i]
	}
	if a, err := netip.ParseAddr(strings.TrimSpace(xff)); err == nil {
		return a.Unmap().String()
	}
	return host
}

func ioReadLimit(r io.Reader, n int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, n))
}
