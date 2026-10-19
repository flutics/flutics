package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/cluster"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/seed"
	"github.com/meadow-platform/meadow/internal/telemetry/schema"
	"github.com/meadow-platform/meadow/internal/testdb"
)

var ctx = context.Background()

// setup returns a seeded service (Acme workspaces, users, example apps).
func setup(t *testing.T) *core.Service {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "telemetry")
	s := core.New(pool, st, cfg)
	if err := seed.Run(ctx, s, "../../examples", "pw-1234567890"); err != nil {
		t.Fatal(err)
	}
	s.InitEvents(events.NewOutbox(pool, "test"))
	pool.Exec(ctx, `update meadow.telemetry set enabled = true, last_sent_at = null, last_payload = null`)
	pool.Exec(ctx, `delete from meadow.jobs`)
	return s
}

type collector struct {
	srv  *httptest.Server
	hits atomic.Int64
	last atomic.Value
}

func newCollector(t *testing.T) *collector {
	c := &collector{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.last.Store(b)
		c.hits.Add(1)
		w.WriteHeader(202)
	}))
	t.Cleanup(c.srv.Close)
	return c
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
	"schema": true, "installation_id": true, "version": true, "go_version": true, "os": true, "arch": true,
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
	rows, _ := s.DB.Query(ctx, `select email from meadow.users union all select name from meadow.users where name <> ''
		union all select name from meadow.workspaces union all select slug from meadow.workspaces
		union all select name from meadow.apps union all select slug from meadow.apps`)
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
	if p.Counts.Apps == "0" || p.Counts.Users == "0" {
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
	for _, tc := range []struct{ k, v, by string }{{"MEADOW_TELEMETRY", "off", "MEADOW_TELEMETRY"}, {"DO_NOT_TRACK", "1", "DO_NOT_TRACK"}} {
		t.Run(tc.k, func(t *testing.T) {
			t.Setenv("MEADOW_TELEMETRY", "")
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
	s.DB.QueryRow(ctx, `select last_sender from meadow.telemetry`).Scan(&by)
	if !strings.HasPrefix(by, "i-") {
		t.Fatalf("last sender %q", by)
	}
}
