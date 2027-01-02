// Command flutics-server runs the Flutics platform: migrations, built-in roles,
// optional seed data, the shell/API origin and the sandboxed content origin.
// Any number of instances can share one Postgres database (and optionally
// Redis); see README "Scaling".
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/flutics/flutics/internal/auth"
	"github.com/flutics/flutics/internal/bootstrap"
	"github.com/flutics/flutics/internal/cgroup"
	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/logx"
	"github.com/flutics/flutics/internal/metrics"
	"github.com/flutics/flutics/internal/opslog"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/ratelimit"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/seed"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/telemetry"
	"github.com/flutics/flutics/internal/tracing"
	"github.com/flutics/flutics/internal/updater"
	"github.com/flutics/flutics/internal/version"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	migrateOnly := flag.Bool("migrate", false, "apply migrations (and seed if enabled) then exit")
	purgeCount := flag.Bool("purge-count", false, "count the deleted rows the daily purge would remove, per workspace, then exit; changes nothing")
	repairOnly := flag.Bool("repair", false, "recreate per-app Postgres roles, grants and RLS policies from live manifests then exit")
	resealOnly := flag.Bool("reseal", false, "re-encrypt stored secrets under the current FLUTICS_SECRET then exit")
	bootstrapAdmin := flag.Bool("bootstrap-admin", false, "create the first org, workspace and Owner when no users exist (uses FLUTICS_BOOTSTRAP_ADMIN_* env)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}
	cfg := config.Load()
	rbac.SetGrantsV2Mode(cfg.GrantsV2)
	level := slog.LevelInfo
	level.UnmarshalText([]byte(cfg.LogLevel))
	log := logx.New(level, cfg.LogFormat)
	slog.SetDefault(log)
	if err := run(cfg, *migrateOnly, *purgeCount, *repairOnly, *resealOnly, *bootstrapAdmin, log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, migrateOnly, purgeCount, repairOnly, resealOnly, bootstrapFlag bool, log *slog.Logger) error {
	if cell, err := config.LoadCell(); err != nil {
		return err
	} else {
		cfg.Cell = cell
	}
	if cfg.Cell.Mode && cfg.Cell.ContentBaseDomain == "" {
		log.Warn("FLUTICS_CONTENT_BASE_DOMAIN is not set: published apps will not open in cell mode")
	}
	if config.IsProduction(cfg.Env) {
		if err := config.ValidateProduction(cfg); err != nil {
			return err
		}
	}
	if cfg.DBAllowInsecure {
		log.Warn("FLUTICS_DB_ALLOW_INSECURE is enabled: database connections may use sslmode=disable; use only on a private network")
	}
	if cfg.PreviousSecret != "" {
		log.Warn("FLUTICS_PREVIOUS_SECRET is set; complete rotation with flutics-server -reseal and remove the previous key when done")
	}
	if !config.IsProduction(cfg.Env) && (cfg.Secret == config.DevSecret || len(cfg.Secret) < 32) {
		if !strings.HasPrefix(cfg.PublicURL, "http://localhost") && !strings.HasPrefix(cfg.PublicURL, "http://127.0.0.1") {
			return errors.New("FLUTICS_SECRET must be set to a random value of at least 32 characters outside local development")
		}
		log.Warn("using the development secret; set FLUTICS_SECRET in any shared environment")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Tracing is off unless FLUTICS_OTLP_ENDPOINT is set; the exporter is a no-op otherwise.
	tcfg := tracing.Load()
	shutdownTracing, err := tracing.Setup(ctx, tcfg, version.Version)
	if err != nil {
		return err
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTracing(flushCtx)
	}()
	if tcfg.Enabled() {
		log.Info("tracing enabled", "endpoint", tcfg.Endpoint)
	}

	var tracer pgx.QueryTracer
	if tcfg.Enabled() {
		tracer = tracing.NewPgxTracer()
	}
	p, err := openWithRetry(ctx, cfg, log, tracer)
	if err != nil {
		return err
	}
	defer p.Close()
	boot := ctx
	if cfg.Cell.Mode {
		boot = org.WithSystem(ctx)
	}
	if purgeCount {
		if err := db.CheckCellDatabaseRole(boot, p, cfg.Cell.Mode); err != nil {
			return err
		}
		store := storage.NewDynamic(&storage.Local{Dir: filepath.Join(cfg.DataDir, "bundles")})
		counts, err := core.New(p, store, cfg).CountDeletedRows(ctx)
		fmt.Println("org\tworkspace\twould_delete\tkept_referenced\toldest_deleted_at")
		for _, c := range counts {
			oldest := "-"
			if c.Oldest != nil {
				oldest = c.Oldest.UTC().Format(time.RFC3339)
			}
			fmt.Printf("%s\t%s\t%d\t%d\t%s\n", c.Org, c.Workspace, c.Delete, c.Kept, oldest)
		}
		return err
	}
	if err := db.CheckCellDatabaseRole(boot, p, cfg.Cell.Mode); err != nil {
		return err
	}
	db.WarnDatabaseRole(boot, p, cfg.Cell.Mode, log)
	// Instances that start together take turns on advisory locks: the first
	// applies migrations and bootstrap data, the others find nothing to do.
	if err := db.ApplyMigrations(boot, p, cfg.MigrateDatabaseURL); err != nil {
		return err
	}
	var operatorStore *opslog.Store
	if opslog.StoreEnabled() {
		operatorStore = opslog.NewStore(p, opslog.RetentionDaysFromEnv(), log)
		log = opslog.WrapLogger(log, operatorStore)
		slog.SetDefault(log)
	}
	if repairOnly {
		if err := db.WithLock(boot, p, db.LockBootstrap, func(*pgxpool.Conn) error {
			if cfg.Cell.Mode {
				return nil
			}
			return rbac.EnsureBuiltins(ctx, p)
		}); err != nil {
			return err
		}
		svc := core.New(p, storage.NewDynamic(&storage.Local{Dir: filepath.Join(cfg.DataDir, "bundles")}), cfg)
		n, err := svc.RepairDatabase(boot, log)
		if err != nil {
			return err
		}
		log.Info("repair complete", "apps", n)
		return nil
	}
	if resealOnly {
		svc := core.New(p, storage.NewDynamic(&storage.Local{Dir: filepath.Join(cfg.DataDir, "bundles")}), cfg)
		rep, err := svc.Reseal(boot)
		if err != nil {
			return err
		}
		log.Info("reseal complete", "instance_settings", rep.InstanceSettings, "idp_configs", rep.IdPConfigs, "connections", rep.Connections, "directory_syncs", rep.DirectorySyncs, "secrets", rep.Secrets)
		return nil
	}
	// Storage: Settings > Storage (stored, secrets sealed) overrides the environment.
	store := storage.NewDynamic(&storage.Local{Dir: filepath.Join(cfg.DataDir, "bundles")})
	svc := core.New(p, store, cfg)
	svc.Limiter.Log = log
	svc.Limiter.Disabled = cfg.DisableRateLimit
	if cfg.Cell.Mode && cfg.Cell.KEKConfigured {
		if n, err := svc.BackfillOrgDEKs(boot); err != nil {
			return fmt.Errorf("org dek backfill: %w", err)
		} else if n > 0 {
			log.Info("org dek backfill", "orgs", n)
		}
	}
	if err := svc.MigrateConnectionOAuthSecrets(boot); err != nil {
		return fmt.Errorf("migrate connection oauth secrets: %w", err)
	}
	if sc, src, err := svc.StorageConfig(boot); err != nil {
		log.Error("storage settings unreadable; using local storage", "err", err)
	} else {
		sc.CellMode = cfg.Cell.Mode
		if backend, err := storage.OpenWith(sc, p); err != nil {
			log.Error("storage misconfigured; using local storage", "source", src, "err", err)
		} else {
			store.Swap(backend)
			log.Info("storage", "backend", backend.Describe(), "source", src)
		}
	}
	if err := svc.MigrateInstanceBrandingAssets(boot); err != nil {
		return fmt.Errorf("migrate instance branding assets: %w", err)
	}

	node := cluster.New(p, cfg.InstanceID, version.Version, log)
	limiter, closeLimiter, err := openLimiter(cfg, p)
	if err != nil {
		return err
	}
	defer closeLimiter()
	svc.Limiter.Backend = limiter
	// One Redis client serves the cache and, when selected, rate limits.
	redis, _ := limiter.(*ratelimit.Redis)
	if redis == nil && cfg.RedisURL != "" {
		if redis, err = ratelimit.NewRedis(cfg.RedisURL); err != nil {
			return fmt.Errorf("REDIS_URL: %w", err)
		}
		defer redis.Close()
	}
	if redis != nil {
		svc.Cache = redis.C
	}

	// Events: transactional outbox in Postgres (default) or in-process.
	var q events.Queue
	var outbox *events.Outbox
	if cfg.Events == "inprocess" {
		ip := events.NewInProcess()
		ip.Log = log
		q = ip
	} else {
		outbox = events.NewOutbox(p, node.ID)
		outbox.Log = log
		q = outbox
	}
	bus := svc.InitEvents(q)
	bus.Log = log
	var seedErr error
	if err := db.WithLock(boot, p, db.LockBootstrap, func(*pgxpool.Conn) error {
		if cfg.Cell.Mode {
			return nil
		}
		if err := rbac.EnsureBuiltins(ctx, p); err != nil {
			return err
		}
		if cfg.Seed {
			seedErr = seed.Run(ctx, svc, cfg.SeedPassword)
		}
		if bootstrapFlag || cfg.BootstrapEmail != "" || cfg.BootstrapPassword != "" {
			if err := bootstrap.Run(ctx, svc, bootstrapOpts(cfg)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if cfg.Cell.Mode {
		if err := svc.EnsureBuiltinsAllOrgs(ctx); err != nil {
			return fmt.Errorf("ensure builtin roles: %w", err)
		}
		if err := svc.EnsureDefaultWorkspaces(ctx); err != nil {
			return fmt.Errorf("ensure default workspaces: %w", err)
		}
	}
	if err := svc.EnsureInstanceAdmins(ctx); err != nil {
		return fmt.Errorf("ensure instance admins: %w", err)
	}
	archiveErr := svc.UpgradeArchiveDDL(boot, log)
	if archiveErr != nil {
		// Archive DDL is an upgrade, not a prerequisite: an app whose stored
		// manifest or schema cannot be upgraded must not stop the cluster from
		// starting. The error stays visible and the next start retries it.
		log.Error("archive DDL upgrade incomplete; serving with unupgraded apps", "err", archiveErr)
	}
	if migrateOnly {
		// A migrate job reports a failed seed or upgrade with a non-zero exit.
		return errors.Join(archiveErr, seedErr)
	}
	if seedErr != nil {
		// Demo data is optional: serve without it rather than restart in a loop
		// (a restart cannot fix it). The error stays visible in the log.
		log.Error("seed failed; serving without complete demo data", "err", seedErr)
	}
	log.Info("cluster", "instance", node.ID, "version", version.Version, "rate_limit", limiter.Kind(), "events", q.Kind(), "db_max_conns", p.Config().MaxConns)
	if cfg.MCPEnabled {
		log.Info("mcp server on", "url", cfg.PublicURL+"/mcp", "auth", "bearer token or session")
	} else {
		log.Info("mcp server off (MCP_SERVER_ENABLED=false)")
	}

	// Background work stops on bg cancel, after HTTP has drained.
	bg, cancelBG := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelBG()
	bgDB := bg
	if cfg.Cell.Mode {
		bgDB = org.WithSystem(bg)
	}
	var wg sync.WaitGroup
	goBG := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }
	if operatorStore != nil {
		operatorStore.Start(bgDB)
	}
	bus.Start(bgDB)
	if svc.Meter != nil {
		svc.Meter.Start(bg)
	}
	goBG(func() { node.RunHeartbeat(bgDB) })
	goBG(func() { svc.RunUsageFlusher(bgDB) })
	svc.StartAuditWriter(bgDB)
	var srv *server.Server
	handlers := map[string]func(string){
		cluster.ChanSettings: func(key string) { svc.OnSettingsChanged(bg, key, log) },
		cluster.ChanApps: func(string) {
			if srv != nil {
				srv.InvalidateAgentTools()
			}
		},
	}
	if outbox != nil {
		handlers[cluster.ChanOutbox] = func(string) { outbox.Wake() }
	}
	handlers[cluster.ChanEmail] = func(string) {
		select {
		case svc.EmailWake() <- struct{}{}:
		default:
		}
	}
	deliveryWake := make(chan struct{}, 1)
	handlers[cluster.ChanDeliveries] = func(string) {
		select {
		case deliveryWake <- struct{}{}:
		default:
		}
	}
	handlers[cluster.ChanRealtime] = svc.WakeRealtime
	goBG(func() { node.Listen(bgDB, p, handlers) })
	goBG(func() { svc.RunEventDispatcher(bg, deliveryWake) })
	goBG(func() { svc.StartEmailDispatcher(bgDB, node.ID, svc.EmailWake()) })
	goBG(func() { svc.PollSettings(bgDB, 30*time.Second, log) })
	goBG(func() {
		tick := time.NewTicker(15 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-bg.Done():
				return
			case <-tick.C:
				st := p.Stat()
				metrics.UpdateDBPool(st.AcquiredConns(), st.IdleConns(), st.TotalConns(), st.MaxConns())
			}
		}
	})

	tel := telemetry.New(svc, node.ID, log)
	upd := updater.New(svc, log)
	srv = server.New(svc)
	srv.Tel, srv.Upd, srv.Node = tel, upd, node.ID
	hashSlots := auth.SlotsFromMemoryCap(cgroup.MemoryCap())
	if p := cgroup.Setup(log); p != nil {
		srv.MemLevel = p.Level
		hashSlots = auth.SlotsFromMemoryCap(p.Limit())
	}
	auth.SetHashConcurrency(hashSlots)
	log.Info("password hash concurrency", "slots", hashSlots)
	jobs := []cluster.Job{
		{Name: "cleanup", Every: 10 * time.Minute, Delay: time.Minute, Run: svc.Cleanup},
		{Name: "retention", Every: 24 * time.Hour, Delay: 2 * time.Minute, Run: svc.RetentionJob},
		{Name: "deleted_purge", Every: 24 * time.Hour, Delay: 5 * time.Minute, Run: svc.PurgeDeletedRows},
		{Name: "realtime_prune", Every: 5 * time.Minute, Delay: 75 * time.Second, Run: svc.PruneRealtimeJob},
		{Name: "upload_cleanup", Every: 15 * time.Minute, Delay: 90 * time.Second, Run: svc.UploadCleanupJob},
		{Name: "oauth_dcr_cleanup", Every: 24 * time.Hour, Delay: 3 * time.Minute, Run: svc.OAuthDCRClientsCleanupJob},
		{Name: "directory_sync", Every: 30 * time.Minute, Delay: 2 * time.Minute, Run: svc.DirectorySyncJob},
		{Name: "cost_schedule_hourly", Every: time.Hour, Delay: 4 * time.Minute, Run: svc.CostScheduleJob("hourly")},
		{Name: "cost_schedule_daily", Every: 24 * time.Hour, Delay: 6 * time.Minute, Run: svc.CostScheduleJob("daily")},
		{Name: "app_schedules", Every: time.Minute, Delay: 30 * time.Second, Run: svc.SchedulesJob},
		{Name: "email_maintenance", Every: 2 * time.Minute, Delay: 45 * time.Second, Run: svc.EmailMaintenanceJob},
	}
	if cfg.Telemetry {
		jobs = append(jobs, tel.Job())
	}
	if cfg.UpdateCheck {
		jobs = append(jobs, upd.Job())
	}
	if cfg.MarketplaceURL != "" && cfg.MarketplaceAutoUpdateInterval > 0 {
		iv := cfg.MarketplaceAutoUpdateInterval
		jobs = append(jobs, cluster.Job{Name: "marketplace_auto_update", Every: iv, Delay: 10 * time.Minute, Run: srv.MarketplaceAutoUpdate})
	}
	sched := &cluster.Scheduler{Node: node, Jobs: jobs}
	sched.Start(bgDB)
	tel.Notice(ctx)
	if cfg.UpdateCheck {
		goBG(func() { _ = upd.Check(bg) })
	}
	if n, _ := cluster.Active(boot, p, 0); n > 1 {
		if sc, _, err := svc.StorageConfig(boot); err == nil && sc.Kind != storage.KindS3 && sc.Kind != storage.KindPostgres {
			log.Warn("several instances share this database but bundle storage is local; use S3-compatible or postgres storage (or a shared volume) so every instance can serve every bundle", "instances", n)
		}
	}

	srv.OperatorLogs = operatorStore
	if d := srv.Deploys(); d.Broker != nil {
		d.OnPublish = func() { srv.InvalidateAgentTools() }
		goBG(func() { d.Run(bg) })
	}
	if redis != nil {
		srv.Degraded = func(ctx context.Context) error {
			if err := redis.Ping(ctx); err != nil {
				return errors.New("redis unavailable")
			}
			return nil
		}
	}
	httpSrv := func(addr string, h http.Handler) *http.Server {
		return &http.Server{
			Addr:              addr,
			Handler:           h,
			ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
			ReadTimeout:       cfg.HTTPReadTimeout,
			WriteTimeout:      cfg.HTTPWriteTimeout,
			IdleTimeout:       cfg.HTTPIdleTimeout,
		}
	}
	api := httpSrv(cfg.Addr, srv.Handler())
	content := httpSrv(cfg.ContentAddr, srv.ContentHandler())
	errc := make(chan error, 2)
	go func() { errc <- api.ListenAndServe() }()
	go func() { errc <- content.ListenAndServe() }()
	log.Info("flutics is running", "shell", cfg.PublicURL, "content", cfg.ContentURL)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			cancelBG()
			return err
		}
	}

	// Graceful shutdown: fail readiness, give the load balancer time to stop
	// routing here, finish in-flight requests, then stop background work.
	log.Info("shutting down", "drain_delay", cfg.DrainDelay, "timeout", cfg.ShutdownTimeout)
	srv.Draining.Store(true)
	time.Sleep(cfg.DrainDelay)
	sctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	srv.CloseStreams() // clients reconnect elsewhere with their cursors
	api.Shutdown(sctx)
	content.Shutdown(sctx)
	cancelBG()
	sched.Wait()
	bus.Stop()
	wg.Wait()
	log.Info("stopped")
	return nil
}

// openLimiter picks the shared rate-limit backend: Redis when REDIS_URL is
// set, else Postgres. "memory" is for a single development instance.
func bootstrapOpts(cfg config.Config) bootstrap.Options {
	org := strings.TrimSpace(cfg.BootstrapOrg)
	ws := strings.TrimSpace(cfg.BootstrapWorkspace)
	return bootstrap.Options{
		Email:     cfg.BootstrapEmail,
		Password:  cfg.BootstrapPassword,
		OrgName:   org,
		OrgSlug:   core.Slugify(org),
		Workspace: ws,
		WsSlug:    core.Slugify(ws),
	}
}

func openLimiter(cfg config.Config, p *pgxpool.Pool) (ratelimit.Backend, func(), error) {
	kind := config.ResolveRateLimitBackend(cfg)
	switch kind {
	case "memory":
		return ratelimit.NewMemory(), func() {}, nil
	case "postgres":
		return ratelimit.NewPostgres(p), func() {}, nil
	case "redis":
		if cfg.RedisURL == "" {
			return nil, nil, errors.New("FLUTICS_RATE_LIMIT_BACKEND=redis needs REDIS_URL")
		}
		r, err := ratelimit.NewRedis(cfg.RedisURL)
		if err != nil {
			return nil, nil, fmt.Errorf("REDIS_URL: %w", err)
		}
		return r, func() { r.Close() }, nil
	}
	return nil, nil, fmt.Errorf("unknown FLUTICS_RATE_LIMIT_BACKEND %q (auto, memory, postgres, redis)", kind)
}

func openWithRetry(ctx context.Context, cfg config.Config, log *slog.Logger, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	opts := db.Options{MaxConns: cfg.DBMaxConns, MinConns: cfg.DBMinConns, IAMAuth: cfg.DBIAMAuth, Region: cfg.DBRegion, Tracer: tracer, OrgIsolation: true, CellMode: cfg.Cell.Mode}
	var last error
	for i := 0; i < 30; i++ {
		p, err := db.OpenWith(ctx, cfg.DatabaseURL, opts)
		if err == nil {
			if pingErr := p.Ping(org.WithSystem(ctx)); pingErr != nil {
				p.Close()
				err = pingErr
			} else {
				return p, nil
			}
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
