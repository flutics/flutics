// Package telemetry sends one anonymous, aggregate usage report per
// installation per day (see README "Telemetry" for every field). It is on by
// default; FLUTICS_TELEMETRY=off or DO_NOT_TRACK=1 turn it off (the
// environment wins), and instance admins can turn it off in Settings.
// Only one instance per cluster sends: the report is a cluster job claimed in
// flutics.jobs.
package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/telemetry/schema"
	"github.com/flutics/flutics/internal/version"
)

// Telemetry collects and sends the report.
type Telemetry struct {
	Svc    *core.Service
	Client *http.Client
	Log    *slog.Logger
	Node   string // instance id recorded as last sender
}

// New returns a sender for svc.
func New(svc *core.Service, node string, log *slog.Logger) *Telemetry {
	if log == nil {
		log = slog.Default()
	}
	return &Telemetry{Svc: svc, Client: &http.Client{Timeout: 10 * time.Second}, Log: log, Node: node}
}

// Container guesses the runtime from well-known environment markers.
func Container() string {
	switch {
	case os.Getenv("ECS_CONTAINER_METADATA_URI_V4") != "" || os.Getenv("ECS_CONTAINER_METADATA_URI") != "":
		return "ecs"
	case os.Getenv("KUBERNETES_SERVICE_HOST") != "":
		return "kubernetes"
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return "docker"
		}
	}
	return "none"
}

// Collect builds the payload that Send would post right now.
func (t *Telemetry) Collect(ctx context.Context) (*schema.Ping, error) {
	db := t.Svc.DB
	edition := "self_hosted"
	if t.Svc.Cfg.Cell.Mode {
		edition = "cell"
	}
	p := &schema.Ping{Schema: schema.Version, Version: strings.TrimPrefix(version.Version, "v"), Edition: edition, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if err := db.QueryRow(ctx, `select installation_id::text from flutics.telemetry where id = 1`).Scan(&p.InstallationID); err != nil {
		return nil, err
	}
	p.Deployment.Container = Container()
	p.Deployment.Instances, _ = cluster.Active(ctx, db, 2*time.Minute)
	if sc, _, err := t.Svc.StorageConfig(ctx); err == nil && (sc.Kind == "s3" || sc.Kind == "postgres") {
		p.Deployment.Storage = sc.Kind
	} else {
		p.Deployment.Storage = "local"
	}
	p.Deployment.RateLimit = t.Svc.Limiter.Kind()
	p.Deployment.Events = "none"
	if t.Svc.Bus != nil {
		p.Deployment.Events = t.Svc.Bus.Queue().Kind()
	}
	var pgv int
	if err := db.QueryRow(ctx, `select current_setting('server_version_num')::int / 10000`).Scan(&pgv); err == nil {
		p.Deployment.Postgres = fmt.Sprint(pgv)
	}
	var ws, users, apps, published int64
	if err := db.QueryRow(ctx, `select (select count(*) from flutics.workspaces), (select count(*) from flutics.users where status = 'active'),
		(select count(*) from flutics.apps where kind = 'app'), (select count(*) from flutics.apps where kind = 'app' and current_version_id is not null)`).
		Scan(&ws, &users, &apps, &published); err != nil {
		return nil, err
	}
	q, _ := t.Svc.UsageLast24h(ctx, "queries")
	a, _ := t.Svc.UsageLast24h(ctx, "actions")
	p.Counts = schema.Counts{Workspaces: schema.Bucket(ws), Users: schema.Bucket(users), Apps: schema.Bucket(apps), PublishedApps: schema.Bucket(published),
		Queries24h: schema.Bucket(q), Actions24h: schema.Bucket(a)}
	if err := db.QueryRow(ctx, `select exists(select 1 from flutics.idp_configs where enabled and issuer <> ''),
		exists(select 1 from flutics.scim_tokens where revoked_at is null), exists(select 1 from flutics.connections where kind = 'snowflake')`).
		Scan(&p.Features.SSO, &p.Features.SCIM, &p.Features.Snowflake); err != nil {
		return nil, err
	}
	p.Features.SSO = p.Features.SSO || t.Svc.Cfg.OIDCIssuer != ""
	return p, nil
}

// Status is what Settings > Telemetry shows.
type Status struct {
	Enabled        bool         `json:"enabled"`       // effective
	AdminEnabled   bool         `json:"admin_enabled"` // the Settings switch
	DisabledBy     string       `json:"disabled_by"`   // FLUTICS_TELEMETRY | DO_NOT_TRACK | admin | ""
	Endpoint       string       `json:"endpoint"`
	IntervalHours  float64      `json:"interval_hours"`
	InstallationID string       `json:"installation_id"`
	LastSentAt     *time.Time   `json:"last_sent_at,omitempty"`
	LastAttemptAt  *time.Time   `json:"last_attempt_at,omitempty"`
	LastError      string       `json:"last_error"`
	LastStatus     string       `json:"last_status"`
	NextRunAt      *time.Time   `json:"next_run_at,omitempty"`
	Payload        *schema.Ping `json:"payload"`
	LastPayload    *schema.Ping `json:"last_payload,omitempty"`
}

func lastErrorFrom(status string) string {
	if status == "" {
		return ""
	}
	if strings.HasPrefix(status, "HTTP ") {
		var code int
		if _, err := fmt.Sscanf(status, "HTTP %d", &code); err == nil && code/100 == 2 {
			return ""
		}
	}
	if strings.HasPrefix(status, "error:") || strings.HasPrefix(status, "HTTP ") {
		return status
	}
	return ""
}

// adminEnabled reads the Settings switch.
func (t *Telemetry) adminEnabled(ctx context.Context) (bool, error) {
	var on bool
	err := t.Svc.DB.QueryRow(ctx, `select enabled from flutics.telemetry where id = 1`).Scan(&on)
	return on, err
}

// Enabled reports whether a report would be sent, and why not.
func (t *Telemetry) Enabled(ctx context.Context) (bool, string, error) {
	if !t.Svc.Cfg.Telemetry {
		return false, t.Svc.Cfg.TelemetryOffBy, nil
	}
	on, err := t.adminEnabled(ctx)
	if err != nil {
		return false, "", err
	}
	if !on {
		return false, "admin", nil
	}
	return true, "", nil
}

// GetStatus returns the current status and the exact payload.
func (t *Telemetry) GetStatus(ctx context.Context) (*Status, error) {
	st := &Status{Endpoint: t.Svc.Cfg.TelemetryURL, IntervalHours: t.Svc.Cfg.TelemetryInterval.Hours()}
	var err error
	if st.Enabled, st.DisabledBy, err = t.Enabled(ctx); err != nil {
		return nil, err
	}
	var last []byte
	if err := t.Svc.DB.QueryRow(ctx, `select installation_id::text, enabled, last_sent_at, last_attempt_at, last_status, last_payload from flutics.telemetry where id = 1`).
		Scan(&st.InstallationID, &st.AdminEnabled, &st.LastSentAt, &st.LastAttemptAt, &st.LastStatus, &last); err != nil {
		return nil, err
	}
	st.LastError = lastErrorFrom(st.LastStatus)
	if len(last) > 0 {
		st.LastPayload = &schema.Ping{}
		json.Unmarshal(last, st.LastPayload)
	}
	t.Svc.DB.QueryRow(ctx, `select next_run_at from flutics.jobs where name = $1`, JobName).Scan(&st.NextRunAt)
	if st.Payload, err = t.Collect(ctx); err != nil {
		return nil, err
	}
	return st, nil
}

// SetEnabled is the Settings switch.
func (t *Telemetry) SetEnabled(ctx context.Context, on bool, userID string) error {
	_, err := t.Svc.DB.Exec(ctx, `update flutics.telemetry set enabled = $1, updated_by = $2, updated_at = now() where id = 1`, on, nullable(userID))
	if err == nil {
		t.Svc.Audit(ctx, "", userID, "", "settings.update", "telemetry", map[string]any{"enabled": on})
	}
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ErrDisabled is returned by Send when telemetry is off.
var ErrDisabled = errors.New("telemetry is disabled")

func requestStatus(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "error: timed out"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "error: timed out"
	}
	return "error: request failed"
}

func (t *Telemetry) recordSuccess(ctx context.Context, status string, payload []byte) {
	rctx := context.WithoutCancel(ctx)
	t.Svc.DB.Exec(rctx, `update flutics.telemetry set last_attempt_at = now(), last_sent_at = now(), last_status = $1, failures = 0, last_sender = $2, last_payload = $3 where id = 1`,
		status, t.Node, payload)
}

func (t *Telemetry) recordFailure(ctx context.Context, status string) {
	rctx := context.WithoutCancel(ctx)
	t.Svc.DB.Exec(rctx, `update flutics.telemetry set last_attempt_at = now(), last_status = $1, failures = failures + 1, last_sender = $2 where id = 1`, status, t.Node)
}

// Send posts the report once. Failures are recorded and returned (the job
// retries and warns); they never affect the server.
func (t *Telemetry) Send(ctx context.Context) error {
	on, _, err := t.Enabled(ctx)
	if err != nil {
		return err
	}
	if !on {
		return ErrDisabled
	}
	t.Svc.FlushUsage(ctx)
	p, err := t.Collect(ctx)
	if err != nil {
		t.recordFailure(ctx, "error: could not build the report")
		return err
	}
	body, _ := json.Marshal(p)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Svc.Cfg.TelemetryURL, bytes.NewReader(body))
	if err != nil {
		t.recordFailure(ctx, "error: could not build the report")
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Flutics/"+p.Version)
	status := ""
	resp, err := t.Client.Do(req)
	if err != nil {
		status = requestStatus(err)
		t.recordFailure(ctx, status)
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	status = fmt.Sprintf("HTTP %d", resp.StatusCode)
	if resp.StatusCode/100 != 2 {
		t.recordFailure(ctx, status)
		return fmt.Errorf("collector answered %d", resp.StatusCode)
	}
	t.recordSuccess(ctx, status, body)
	return nil
}

func (t *Telemetry) scheduleRetry(ctx context.Context) {
	var failures int
	if err := t.Svc.DB.QueryRow(ctx, `select failures from flutics.telemetry where id = 1`).Scan(&failures); err != nil || failures > 3 {
		return
	}
	t.Svc.DB.Exec(ctx, `update flutics.jobs set next_run_at = least(next_run_at, now() + interval '1 hour') where name = $1`, JobName)
}

func (t *Telemetry) maybeWarn(ctx context.Context) {
	tag, err := t.Svc.DB.Exec(ctx, `update flutics.telemetry set last_warned_at = now()
		where id = 1 and (last_warned_at is null or last_warned_at < now() - interval '24 hours')`)
	if err != nil || tag.RowsAffected() != 1 {
		return
	}
	var status string
	var nextRun *time.Time
	t.Svc.DB.QueryRow(ctx, `select last_status from flutics.telemetry where id = 1`).Scan(&status)
	t.Svc.DB.QueryRow(ctx, `select next_run_at from flutics.jobs where name = $1`, JobName).Scan(&nextRun)
	host := t.Svc.Cfg.TelemetryURL
	if u, err := url.Parse(t.Svc.Cfg.TelemetryURL); err == nil && u.Host != "" {
		host = u.Host
	}
	retry := "soon"
	if nextRun != nil {
		retry = nextRun.UTC().Format(time.RFC3339)
	}
	t.Log.Warn("telemetry report failed",
		"host", host, "status", status, "retry_at", retry,
		"off", "FLUTICS_TELEMETRY=off or Settings > Telemetry")
}

// JobName is the cluster job that sends the report.
const JobName = "telemetry"

// Job runs Send on one instance per interval, after the start-up delay, with jitter.
func (t *Telemetry) Job() cluster.Job {
	every := t.Svc.Cfg.TelemetryInterval
	jitter := time.Hour
	if every < 10*time.Hour {
		jitter = every / 10
	}
	return cluster.Job{Name: JobName, Every: every, Jitter: jitter, Delay: t.Svc.Cfg.TelemetryDelay, Run: func(ctx context.Context) error {
		err := t.Send(ctx)
		if errors.Is(err, ErrDisabled) {
			return nil
		}
		if err != nil {
			t.scheduleRetry(ctx)
			t.maybeWarn(ctx)
			t.Log.Debug("telemetry not sent", "err", err)
		} else {
			t.Log.Debug("telemetry sent", "endpoint", t.Svc.Cfg.TelemetryURL)
		}
		return err
	}}
}

// Notice logs the one-line start-up message.
func (t *Telemetry) Notice(ctx context.Context) {
	on, by, err := t.Enabled(ctx)
	switch {
	case err != nil:
	case on:
		t.Log.Info("telemetry is on: one anonymous usage report per day (fields in README, Telemetry); disable with FLUTICS_TELEMETRY=off or Settings > Telemetry", "endpoint", t.Svc.Cfg.TelemetryURL)
	case by == "admin":
		t.Log.Info("telemetry is off (Settings > Telemetry)")
	default:
		t.Log.Info("telemetry is off (" + by + ")")
	}
}
