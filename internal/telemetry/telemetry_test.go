package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/events"
	"github.com/flutics/flutics/internal/seed"
	"github.com/flutics/flutics/internal/telemetry/schema"
	"github.com/flutics/flutics/internal/testdb"
)

var ctx = context.Background()

// setup returns a seeded service (Acme workspaces, users, example apps).
func setup(t *testing.T) *core.Service {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "telemetry")
	s := core.New(pool, st, cfg)
	if err := seed.Run(ctx, s, "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	s.InitEvents(events.NewOutbox(pool, "test"))
	pool.Exec(ctx, `update flutics.telemetry set enabled = true, last_sent_at = null, last_payload = null, last_attempt_at = null, failures = 0, last_warned_at = null`)
	pool.Exec(ctx, `delete from flutics.jobs`)
	return s
}

func ensureJob(t *testing.T, s *core.Service, next time.Duration) {
	t.Helper()
	s.DB.Exec(ctx, `insert into flutics.jobs(name, next_run_at) values ($1, now() + make_interval(secs => $2))
		on conflict (name) do update set next_run_at = excluded.next_run_at`, JobName, next.Seconds())
}

type collector struct {
	srv    *httptest.Server
	hits   atomic.Int64
	last   atomic.Value
	status atomic.Int32
}

func newCollector(t *testing.T) *collector {
	return newStatusCollector(t, 202)
}

func newStatusCollector(t *testing.T, code int) *collector {
	c := &collector{}
	c.status.Store(int32(code))
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.last.Store(b)
		c.hits.Add(1)
		w.WriteHeader(int(c.status.Load()))
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func runTelemetryJob(t *testing.T, tel *Telemetry) error {
	t.Helper()
	return tel.Job().Run(ctx)
}

func warnLogger(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})), &buf
}

// clone returns a service on the same database with a modified config.
func clone(s *core.Service, edit func(*config.Config)) *core.Service {
	cfg := s.Cfg
	edit(&cfg)
	cp := core.New(s.DB, s.Store, cfg)
	cp.Bus, cp.Limiter = s.Bus, s.Limiter
	return cp
}

func withURL(s *core.Service, url string) *core.Service {
	return clone(s, func(c *config.Config) {
		c.TelemetryURL, c.Telemetry, c.TelemetryOffBy = url, true, ""
	})
}

// allowedKeys is the complete list of JSON paths a ping may contain.
var allowedKeys = map[string]bool{
	"schema": true, "installation_id": true, "version": true, "edition": true, "go_version": true, "os": true, "arch": true,
	"deployment": true, "deployment.container": true, "deployment.instances": true, "deployment.storage": true,
	"deployment.rate_limit": true, "deployment.events": true, "deployment.postgres": true,
	"counts": true, "counts.workspaces": true, "counts.users": true, "counts.apps": true, "counts.published_apps": true,
	"counts.queries_24h": true, "counts.actions_24h": true,
	"features": true, "features.sso": true, "features.scim": true, "features.snowflake": true,
}

func walk(prefix string, v any, out map[string]any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	for k, x := range m {
		p := k
		if prefix != "" {
			p = prefix + "." + k
		}
		out[p] = x
		walk(p, x, out)
	}
}

func TestPayloadHasNoPII(t *testing.T) {
	s := setup(t)
	c := newCollector(t)
	tel := New(withURL(s, c.srv.URL), "i-test", nil)
	if err := tel.Send(ctx); err != nil {
		t.Fatal(err)
	}
	body := c.last.Load().([]byte)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	paths := map[string]any{}
	walk("", m, paths)
	for p := range paths {
		if !allowedKeys[p] {
			t.Errorf("unexpected field %q in payload", p)
		}
	}
	for p := range allowedKeys {
		if _, ok := paths[p]; !ok {
			t.Errorf("missing field %q", p)
		}
	}
	// No value may contain personal or identifying data from the installation.
	forbidden := []string{"@"}
	if h, err := os.Hostname(); err == nil && h != "" {
		forbidden = append(forbidden, h)
	}
	rows, _ := s.DB.Query(ctx, `select email from flutics.users union all select name from flutics.users where name <> ''
		union all select name from flutics.workspaces union all select slug from flutics.workspaces
		union all select name from flutics.apps union all select slug from flutics.apps`)
	for rows.Next() {
		var v string
		rows.Scan(&v)
		forbidden = append(forbidden, v)
	}
	rows.Close()
	if len(forbidden) < 10 {
		t.Fatalf("seed data missing: %v", forbidden)
	}
	text := string(body)
	for _, f := range forbidden {
		if strings.Contains(text, `"`+f+`"`) || (f == "@" && strings.Contains(text, f)) {
			t.Errorf("payload contains %q: %s", f, text)
		}
	}
	// Struct fields: only the documented ones, and nothing named like PII.
	for _, typ := range []reflect.Type{reflect.TypeOf(schema.Ping{}), reflect.TypeOf(schema.Deployment{}), reflect.TypeOf(schema.Counts{}), reflect.TypeOf(schema.Features{})} {
		for i := 0; i < typ.NumField(); i++ {
			n := strings.ToLower(typ.Field(i).Name)
			for _, bad := range []string{"email", "name", "host", "ip", "addr", "sql", "secret", "token", "url"} {
				if strings.Contains(n, bad) {
					t.Errorf("%s.%s looks like PII", typ.Name(), typ.Field(i).Name)
				}
			}
		}
	}
	var p schema.Ping
	json.Unmarshal(body, &p)
	if err := p.Validate(); err != nil {
		t.Fatalf("payload does not validate: %v (%s)", err, text)
	}
	if p.Counts.Users == "0" {
		t.Fatalf("counts not collected: %s", text)
	}
	// The status endpoint shows the payload that was sent.
	st, err := tel.GetStatus(ctx)
	if err != nil || st.LastPayload == nil || st.LastPayload.InstallationID != p.InstallationID || st.LastStatus != "HTTP 202" {
		t.Fatalf("status %+v %v", st, err)
	}
}

func TestOffByEnvironment(t *testing.T) {
	s := setup(t)
	c := newCollector(t)
	for _, tc := range []struct{ k, v, by string }{{"FLUTICS_TELEMETRY", "off", "FLUTICS_TELEMETRY"}, {"DO_NOT_TRACK", "1", "DO_NOT_TRACK"}} {
		t.Run(tc.k, func(t *testing.T) {
			t.Setenv("FLUTICS_TELEMETRY", "")
			t.Setenv("DO_NOT_TRACK", "")
			t.Setenv(tc.k, tc.v)
			cfg := config.Load()
			if cfg.Telemetry || cfg.TelemetryOffBy != tc.by {
				t.Fatalf("config: telemetry=%v by=%q", cfg.Telemetry, cfg.TelemetryOffBy)
			}
			cp := clone(s, func(x *config.Config) {
				x.Telemetry, x.TelemetryOffBy, x.TelemetryURL = cfg.Telemetry, cfg.TelemetryOffBy, c.srv.URL
			})
			tel := New(cp, "i-test", nil)
			if err := tel.Send(ctx); err != ErrDisabled {
				t.Fatalf("send: %v", err)
			}
			// The env wins over the Settings switch.
			tel.SetEnabled(ctx, true, "")
			st, _ := tel.GetStatus(ctx)
			if st.Enabled || st.DisabledBy != tc.by {
				t.Fatalf("status %+v", st)
			}
		})
	}
	if c.hits.Load() != 0 {
		t.Fatalf("%d pings sent while disabled", c.hits.Load())
	}
}

func TestOffByAdmin(t *testing.T) {
	s := setup(t)
	c := newCollector(t)
	tel := New(withURL(s, c.srv.URL), "i-test", nil)
	if err := tel.SetEnabled(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	defer tel.SetEnabled(ctx, true, "")
	if err := tel.Send(ctx); err != ErrDisabled {
		t.Fatalf("send: %v", err)
	}
	if c.hits.Load() != 0 {
		t.Fatal("sent while disabled by admin")
	}
}

// Two instances (two nodes with their own schedulers) share one database:
// the daily report is sent once.
func TestSingleSenderAcrossInstances(t *testing.T) {
	s := setup(t)
	c := newCollector(t)
	svc := clone(s, func(x *config.Config) {
		x.TelemetryURL, x.Telemetry, x.TelemetryDelay, x.TelemetryInterval = c.srv.URL, true, 0, 24*time.Hour
	})
	run, cancel := context.WithCancel(ctx)
	scheds := []*cluster.Scheduler{}
	for _, id := range []string{"i-one", "i-two", "i-three"} {
		node := cluster.New(s.DB, id, "test", nil)
		tel := New(svc, id, nil)
		sc := &cluster.Scheduler{Node: node, Jobs: []cluster.Job{tel.Job()}, Tick: 20 * time.Millisecond}
		sc.Start(run)
		scheds = append(scheds, sc)
	}
	time.Sleep(1500 * time.Millisecond)
	cancel()
	for _, sc := range scheds {
		sc.Wait()
	}
	if n := c.hits.Load(); n != 1 {
		t.Fatalf("collector received %d pings from 3 instances, want 1", n)
	}
	var by string
	s.DB.QueryRow(ctx, `select last_sender from flutics.telemetry`).Scan(&by)
	if !strings.HasPrefix(by, "i-") {
		t.Fatalf("last sender %q", by)
	}
}

func TestFailureRetriesHourlyThenDaily(t *testing.T) {
	s := setup(t)
	c := newStatusCollector(t, 503)
	tel := New(withURL(s, c.srv.URL), "i-test", nil)
	ensureJob(t, s, 24*time.Hour)

	if err := runTelemetryJob(t, tel); err == nil {
		t.Fatal("want send error")
	}
	var failures int
	var lastSent *time.Time
	s.DB.QueryRow(ctx, `select failures, last_sent_at from flutics.telemetry where id = 1`).Scan(&failures, &lastSent)
	if failures != 1 || lastSent != nil {
		t.Fatalf("failures=%d last_sent_at=%v", failures, lastSent)
	}
	var next time.Time
	s.DB.QueryRow(ctx, `select next_run_at from flutics.jobs where name = $1`, JobName).Scan(&next)
	if d := time.Until(next); d < 50*time.Minute || d > 70*time.Minute {
		t.Fatalf("next_run_at in %v, want ~1h", d)
	}
	st, err := tel.GetStatus(ctx)
	if err != nil || st.LastError != "HTTP 503" || st.LastSentAt != nil {
		t.Fatalf("status %+v err=%v", st, err)
	}

	for i := 0; i < 2; i++ {
		s.DB.Exec(ctx, `update flutics.jobs set next_run_at = now() + interval '24 hours' where name = $1`, JobName)
		if err := runTelemetryJob(t, tel); err == nil {
			t.Fatal("want send error")
		}
	}
	s.DB.Exec(ctx, `update flutics.jobs set next_run_at = now() + interval '24 hours' where name = $1`, JobName)
	var beforeNext time.Time
	s.DB.QueryRow(ctx, `select next_run_at from flutics.jobs where name = $1`, JobName).Scan(&beforeNext)
	if err := runTelemetryJob(t, tel); err == nil {
		t.Fatal("want send error")
	}
	var afterNext time.Time
	s.DB.QueryRow(ctx, `select next_run_at from flutics.jobs where name = $1`, JobName).Scan(&afterNext)
	if d := afterNext.Sub(beforeNext); d < -time.Second || d > time.Second {
		t.Fatalf("4th failure changed next_run_at from %v to %v", beforeNext, afterNext)
	}
	if time.Until(afterNext) < 20*time.Hour {
		t.Fatalf("next_run_at %v, want ~24h ahead", afterNext)
	}
	s.DB.QueryRow(ctx, `select failures from flutics.telemetry where id = 1`).Scan(&failures)
	if failures != 4 {
		t.Fatalf("failures=%d", failures)
	}
}

func TestSuccessResetsFailures(t *testing.T) {
	s := setup(t)
	c := newStatusCollector(t, 503)
	tel := New(withURL(s, c.srv.URL), "i-test", nil)
	ensureJob(t, s, time.Hour)
	runTelemetryJob(t, tel)
	c.status.Store(202)
	if err := runTelemetryJob(t, tel); err != nil {
		t.Fatal(err)
	}
	var failures int
	var lastSent *time.Time
	s.DB.QueryRow(ctx, `select failures, last_sent_at from flutics.telemetry where id = 1`).Scan(&failures, &lastSent)
	if failures != 0 || lastSent == nil {
		t.Fatalf("failures=%d last_sent=%v", failures, lastSent)
	}
	st, _ := tel.GetStatus(ctx)
	if st.LastError != "" {
		t.Fatalf("last_error %q", st.LastError)
	}
}

func TestFailureWarnOncePerDay(t *testing.T) {
	s := setup(t)
	c := newStatusCollector(t, 503)
	log, buf := warnLogger(t)
	tel1 := New(withURL(s, c.srv.URL), "i-one", log)
	tel2 := New(withURL(s, c.srv.URL), "i-two", log)
	ensureJob(t, s, time.Hour)
	for _, tel := range []*Telemetry{tel1, tel2} {
		if err := runTelemetryJob(t, tel); err == nil {
			t.Fatal("want error")
		}
	}
	if strings.Count(buf.String(), "level=WARN") != 1 {
		t.Fatalf("warns:\n%s", buf.String())
	}
	buf.Reset()
	if err := runTelemetryJob(t, tel1); err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("second failure warned again:\n%s", buf.String())
	}
}
