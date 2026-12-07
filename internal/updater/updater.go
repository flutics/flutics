package updater

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/version"
)

const JobName = "update_check"

const minForceInterval = 10 * time.Second

// ErrNotConfigured means FLUTICS_UPDATER_URL or FLUTICS_UPDATER_TOKEN is unset.
var ErrNotConfigured = errors.New("update apply is not configured")

// ErrForceThrottled is returned when manual checks are requested too often.
var ErrForceThrottled = errors.New("update check was run recently; try again in a few seconds")

// ErrForceBusy is returned when a manual check is already running.
var ErrForceBusy = errors.New("update check already in progress")

// ErrNoUpdateImage means FLUTICS_UPDATE_IMAGE is unset.
var ErrNoUpdateImage = errors.New("FLUTICS_UPDATE_IMAGE is not set")

// ErrApplyInProgress is returned when an update apply is already running.
var ErrApplyInProgress = errors.New("update already in progress")

// Status is exposed to instance admins.
type Status struct {
	Enabled              bool       `json:"enabled"`
	DisabledBy           string     `json:"disabled_by"`
	Image                string     `json:"image"`
	CurrentVersion       string     `json:"current_version"`
	LatestVersion        string     `json:"latest_version"`
	UpdateAvailable      bool       `json:"update_available"`
	CheckedAt            *time.Time `json:"checked_at,omitempty"`
	LastError            string     `json:"last_error,omitempty"`
	ApplyAvailable       bool       `json:"apply_available"`
	ManualCheckAvailable bool       `json:"manual_check_available"`
	LookupNote           string     `json:"lookup_note,omitempty"`
}

// Updater checks the configured container registry for newer releases.
type Updater struct {
	Svc        *core.Service
	Client     *http.Client
	Log        *slog.Logger
	PGDumpPath string // override for tests
	listTags   tagLister

	forceMu     sync.Mutex
	forceBusy   bool
	lastForceAt time.Time

	applyMu   sync.Mutex
	applyBusy bool
}

// SetTagFetcher overrides registry tag listing (tests).
func (u *Updater) SetTagFetcher(fn func(ctx context.Context, client *http.Client, image string) ([]string, error)) {
	u.listTags = fn
}

// New returns an updater for svc.
func New(svc *core.Service, log *slog.Logger) *Updater {
	if log == nil {
		log = slog.Default()
	}
	return &Updater{
		Svc:        svc,
		Client:     &http.Client{Timeout: 20 * time.Second},
		Log:        log,
		PGDumpPath: strings.TrimSpace(os.Getenv("FLUTICS_PG_DUMP_PATH")),
		listTags:   fetchTags,
	}
}

func (u *Updater) runningVersion() string {
	return strings.TrimPrefix(strings.TrimSpace(version.Version), "v")
}

func (u *Updater) enabled() (bool, string) {
	hasRelease := strings.TrimSpace(u.Svc.Cfg.ReleaseURL) != ""
	hasImage := strings.TrimSpace(u.Svc.Cfg.UpdateImage) != ""
	if !hasRelease && !hasImage {
		return false, "FLUTICS_UPDATE_IMAGE"
	}
	if !u.Svc.Cfg.UpdateCheck {
		if u.Svc.Cfg.UpdateCheckOffBy != "" {
			return false, u.Svc.Cfg.UpdateCheckOffBy
		}
		return false, "FLUTICS_UPDATE_CHECK"
	}
	return true, ""
}

func (u *Updater) applyConfigured() bool {
	return u.Svc.Cfg.UpdaterURL != "" && u.Svc.Cfg.UpdaterToken != ""
}

// GetStatus reads the last check from the database.
func (u *Updater) GetStatus(ctx context.Context) (*Status, error) {
	on, by := u.enabled()
	st := &Status{
		Enabled:              on,
		DisabledBy:           by,
		Image:                u.Svc.Cfg.UpdateImage,
		CurrentVersion:       u.runningVersion(),
		ApplyAvailable:       u.applyConfigured(),
		ManualCheckAvailable: strings.TrimSpace(u.Svc.Cfg.ReleaseURL) != "" || strings.TrimSpace(u.Svc.Cfg.UpdateImage) != "",
	}
	if !on && by == "DO_NOT_TRACK" {
		st.LookupNote = "Manual check queries the release feed or container registry; no Flutics telemetry is sent."
	}
	if u.Svc.DB != nil {
		var latest, lastErr string
		var at *time.Time // NULL until the first check
		err := u.Svc.DB.QueryRow(ctx, `select coalesce(latest_version, ''), checked_at, coalesce(last_error, '') from flutics.update_check where id = 1`).Scan(&latest, &at, &lastErr)
		if err != nil {
			return st, err
		}
		if latest != "" {
			st.LatestVersion = latest
			st.UpdateAvailable = compareSemver(st.LatestVersion, st.CurrentVersion) > 0
		}
		st.CheckedAt = at
		st.LastError = lastErr
	}
	return st, nil
}

// Check queries the release feed and/or registry and stores the newest version.
func (u *Updater) Check(ctx context.Context) error {
	on, _ := u.enabled()
	if !on {
		return nil
	}
	return u.lookup(ctx)
}

// lookup is Check without the automatic-check switch, which a manual check ignores.
func (u *Updater) lookup(ctx context.Context) error {
	if releaseURL := strings.TrimSpace(u.Svc.Cfg.ReleaseURL); releaseURL != "" {
		feedErr := u.checkRelease(ctx)
		if feedErr == nil {
			return nil
		}
		if strings.TrimSpace(u.Svc.Cfg.UpdateImage) == "" {
			u.Log.Debug("release feed check failed", "err", feedErr)
			return feedErr
		}
		u.Log.Debug("release feed check failed, trying registry", "err", feedErr)
	}
	if strings.TrimSpace(u.Svc.Cfg.UpdateImage) != "" {
		return u.checkRegistry(ctx)
	}
	return nil
}

// ForceCheck runs a registry lookup immediately (admin manual check).
func (u *Updater) ForceCheck(ctx context.Context) error {
	if strings.TrimSpace(u.Svc.Cfg.ReleaseURL) == "" && strings.TrimSpace(u.Svc.Cfg.UpdateImage) == "" {
		return ErrNoUpdateImage
	}
	u.forceMu.Lock()
	if u.forceBusy {
		u.forceMu.Unlock()
		return ErrForceBusy
	}
	if !u.lastForceAt.IsZero() && time.Since(u.lastForceAt) < minForceInterval {
		u.forceMu.Unlock()
		return ErrForceThrottled
	}
	u.forceBusy = true
	u.forceMu.Unlock()
	defer func() {
		u.forceMu.Lock()
		u.forceBusy = false
		u.lastForceAt = time.Now()
		u.forceMu.Unlock()
	}()
	return u.lookup(ctx)
}

func (u *Updater) checkRegistry(ctx context.Context) error {
	current := u.runningVersion()
	image := u.Svc.Cfg.UpdateImage
	tags, err := u.listTags(ctx, u.Client, image)
	if err != nil {
		u.Log.Debug("update check failed", "image", image, "err", err)
		_, dbErr := u.Svc.DB.Exec(ctx, `update flutics.update_check set checked_at = now(), image = $1, current_version = $2, last_error = $3 where id = 1`,
			image, current, err.Error())
		return dbErr
	}
	latest := newestInMajor(tags, current)
	_, err = u.Svc.DB.Exec(ctx, `update flutics.update_check set checked_at = now(), image = $1, current_version = $2, latest_version = nullif($3, ''), last_error = '' where id = 1`,
		image, current, latest)
	return err
}

// Job runs Check on one instance about every six hours.
func (u *Updater) Job() cluster.Job {
	every := u.Svc.Cfg.UpdateInterval
	return cluster.Job{
		Name:   JobName,
		Every:  every,
		Jitter: every / 12,
		Delay:  0,
		Run: func(ctx context.Context) error {
			return u.Check(ctx)
		},
	}
}

// BeginApply snapshots Postgres, writes an audit row, and marks apply in flight.
func (u *Updater) BeginApply(ctx context.Context, actorID string) (string, error) {
	if !u.applyConfigured() {
		return "", ErrNotConfigured
	}
	u.applyMu.Lock()
	if u.applyBusy {
		u.applyMu.Unlock()
		return "", ErrApplyInProgress
	}
	u.applyBusy = true
	u.applyMu.Unlock()

	path, err := u.snapshotDB(ctx)
	if err != nil {
		u.clearApplyBusy()
		return "", err
	}
	if u.Svc.DB != nil {
		u.Svc.Audit(ctx, "", actorID, "", "instance.update.apply", u.runningVersion(), map[string]any{
			"snapshot": path,
			"image":    u.Svc.Cfg.UpdateImage,
		})
	}
	return path, nil
}

func (u *Updater) clearApplyBusy() {
	u.applyMu.Lock()
	u.applyBusy = false
	u.applyMu.Unlock()
}

// FinishApply calls Watchtower and clears the in-flight apply lock.
func (u *Updater) FinishApply(ctx context.Context) error {
	defer u.clearApplyBusy()
	err := u.callWatchtower(ctx)
	if err != nil && u.Svc.DB != nil {
		_, _ = u.Svc.DB.Exec(ctx, `update flutics.update_check set last_error = $1 where id = 1`, err.Error())
	}
	return err
}

func (u *Updater) callWatchtower(ctx context.Context) error {
	url := strings.TrimRight(u.Svc.Cfg.UpdaterURL, "/") + "/v1/update"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+u.Svc.Cfg.UpdaterToken)
	resp, err := u.Client.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if resp.StatusCode/100 != 2 && resp.StatusCode != 204 {
		return fmt.Errorf("updater HTTP %d", resp.StatusCode)
	}
	return nil
}

// Apply snapshots Postgres, triggers Watchtower, and writes an audit row (synchronous).
func (u *Updater) Apply(ctx context.Context, actorID string) (string, error) {
	path, err := u.BeginApply(ctx, actorID)
	if err != nil {
		return "", err
	}
	if err := u.FinishApply(ctx); err != nil {
		return path, err
	}
	return path, nil
}

func (u *Updater) pgDump() string {
	if u.PGDumpPath != "" {
		return u.PGDumpPath
	}
	return "pg_dump"
}

func (u *Updater) snapshotDB(ctx context.Context) (string, error) {
	dir := filepath.Join(u.Svc.Cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("pre-update-%s.dump", time.Now().UTC().Format("20060102T%H%M%SZ"))
	path := filepath.Join(dir, name)
	dbURL := u.Svc.Cfg.PgDumpDatabaseURL()
	cmd := exec.CommandContext(ctx, u.pgDump(), "--dbname="+dbURL, "-Fc", "-f", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", pgDumpFailure(out)
	}
	u.pruneBackups(dir, 3)
	return path, nil
}

func (u *Updater) pruneBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var dumps []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".dump") {
			continue
		}
		dumps = append(dumps, filepath.Join(dir, e.Name()))
	}
	sort.Strings(dumps)
	for len(dumps) > keep {
		os.Remove(dumps[0])
		dumps = dumps[1:]
	}
}
