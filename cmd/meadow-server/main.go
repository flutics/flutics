// Command meadow-server runs the Meadow platform: migrations, built-in roles,
// optional seed data, the shell/API origin and the sandboxed content origin.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/flutics/meadow/internal/config"
	"github.com/flutics/meadow/internal/core"
	"github.com/flutics/meadow/internal/db"
	"github.com/flutics/meadow/internal/events"
	"github.com/flutics/meadow/internal/rbac"
	"github.com/flutics/meadow/internal/seed"
	"github.com/flutics/meadow/internal/server"
	"github.com/flutics/meadow/internal/storage"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply migrations (and seed if enabled) then exit")
	flag.Parse()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(*migrateOnly, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(migrateOnly bool, log *slog.Logger) error {
	cfg := config.Load()
	if cfg.Secret == config.DevSecret || len(cfg.Secret) < 32 {
		if !strings.HasPrefix(cfg.PublicURL, "http://localhost") && !strings.HasPrefix(cfg.PublicURL, "http://127.0.0.1") {
			return errors.New("MEADOW_SECRET must be set to a random value of at least 32 characters outside local development")
		}
		log.Warn("using the development secret; set MEADOW_SECRET in any shared environment")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	p, err := openWithRetry(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	defer p.Close()
	if err := db.Migrate(ctx, p); err != nil {
		return err
	}
	if err := rbac.EnsureBuiltins(ctx, p); err != nil {
		return err
	}
	// Storage: Settings > Storage (stored, secrets sealed) overrides the environment.
	store := storage.NewDynamic(&storage.Local{Dir: filepath.Join(cfg.DataDir, "bundles")})
	svc := core.New(p, store, cfg)
	if sc, src, err := svc.StorageConfig(ctx); err != nil {
		log.Error("storage settings unreadable; using local storage", "err", err)
	} else if backend, err := storage.Open(sc); err != nil {
		log.Error("storage misconfigured; using local storage", "source", src, "err", err)
	} else {
		store.Swap(backend)
		log.Info("storage", "backend", backend.Describe(), "source", src)
	}
	// Event bus: queue from Settings > Events or the environment; in-process fallback.
	var q events.Queue = events.NewInProcess()
	if ec, src, err := svc.EventsConfig(ctx); err != nil {
		log.Error("event settings unreadable; using the in-process queue", "err", err)
	} else if eq, err := events.Open(ec); err != nil {
		log.Error("event queue misconfigured; using the in-process queue", "source", src, "err", err)
	} else {
		q = eq
		log.Info("event queue", "kind", q.Kind(), "source", src)
	}
	bus := svc.InitEvents(q)
	bus.Log = log
	bus.Start(ctx)
	defer bus.Stop()
	if cfg.Seed {
		if err := seed.Run(ctx, svc, cfg.ExamplesDir, cfg.SeedPassword); err != nil {
			return err
		}
	}
	if migrateOnly {
		return nil
	}
	srv := server.New(svc)
	api := &http.Server{Addr: cfg.Addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	content := &http.Server{Addr: cfg.ContentAddr, Handler: srv.ContentHandler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 2)
	go func() { errc <- api.ListenAndServe() }()
	go func() { errc <- content.ListenAndServe() }()
	log.Info("meadow is running", "shell", cfg.PublicURL, "content", cfg.ContentURL)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	api.Shutdown(sctx)
	content.Shutdown(sctx)
	return nil
}

func openWithRetry(ctx context.Context, url string, log *slog.Logger) (*pgxpool.Pool, error) {
	var last error
	for i := 0; i < 30; i++ {
		p, err := db.Open(ctx, url)
		if err == nil {
			if err = p.Ping(ctx); err == nil {
				return p, nil
			}
			p.Close()
		}
		last = err
		log.Info("waiting for database", "err", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil, last
}
