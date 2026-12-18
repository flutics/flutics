package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/ratelimit"
	"github.com/flutics/flutics/internal/storage"
)

func TestClientIPTrustedProxies(t *testing.T) {
	trusted, _ := config.ParseCIDRs("10.0.0.0/8, 192.168.1.5")
	cases := []struct {
		remote, xff, want string
		trusted           []netip.Prefix
	}{
		{"203.0.113.9:5000", "1.2.3.4", "203.0.113.9", trusted},             // untrusted peer: XFF ignored
		{"10.0.1.2:5000", "198.51.100.7", "198.51.100.7", trusted},          // ALB → client
		{"10.0.1.2:5000", "6.6.6.6, 198.51.100.7", "198.51.100.7", trusted}, // spoofed left entry ignored
		{"10.0.1.2:5000", "198.51.100.7, 192.168.1.5", "198.51.100.7", trusted},
		{"10.0.1.2:5000", "", "10.0.1.2", trusted},
		{"10.0.1.2:5000", "not-an-ip", "10.0.1.2", trusted},
		{"10.0.1.2:5000", "198.51.100.7", "10.0.1.2", nil}, // nothing trusted by default
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ClientIP(r, c.trusted); got != c.want {
			t.Errorf("remote %s xff %q: got %s want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestHealthAndReadiness(t *testing.T) {
	e := setup(t)
	get := func(p string) (int, string) {
		resp, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if st, _ := get("/healthz"); st != 200 {
		t.Fatalf("healthz %d", st)
	}
	if st, b := get("/readyz"); st != 200 {
		t.Fatalf("readyz %d %s", st, b)
	}
}

func TestRedisOutageDegradesReadiness(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	hung, err := net.Listen("tcp", "127.0.0.1:0") // accepts, never answers
	if err != nil {
		t.Fatal(err)
	}
	defer hung.Close()
	r, err := ratelimit.NewRedis("redis://" + hung.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	e.svc.Limiter.Backend, e.server.Degraded = r, r.Ping

	start := time.Now()
	resp, err := http.Get(e.srv.URL + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(string(b), "ready (degraded: ") {
		t.Fatalf("readyz %d %s", resp.StatusCode, b)
	}
	if st := owner.do("GET", "/api/v1/me", nil, nil); st != 200 {
		t.Fatalf("api request during outage: %d", st)
	}
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Fatalf("two requests during outage took %s", d)
	}
}

func TestReadinessDraining(t *testing.T) {
	s := New(&core.Service{})
	s.Draining.Store(true)
	w := httptest.NewRecorder()
	s.readyz(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 503 {
		t.Fatalf("draining readyz %d", w.Code)
	}
	w = httptest.NewRecorder()
	s.healthz(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 {
		t.Fatalf("healthz while draining %d", w.Code)
	}
}

func TestTelemetrySettingsOverHTTP(t *testing.T) {
	e := setup(t)
	owner, admin, member := e.login("owner"), e.login("admin"), e.login("member")
	for _, c := range []*client{admin, member} {
		if st := c.do("GET", "/api/v1/admin/telemetry", nil, nil); st != 403 {
			t.Fatalf("non-instance-admin reading telemetry: %d", st)
		}
		if st := c.do("PUT", "/api/v1/admin/telemetry", map[string]any{"enabled": false}, nil); st != 403 {
			t.Fatalf("non-instance-admin switching telemetry: %d", st)
		}
		if st := c.do("GET", "/api/v1/admin/cluster", nil, nil); st != 403 {
			t.Fatalf("non-instance-admin reading cluster: %d", st)
		}
	}
	var st struct {
		Enabled      bool           `json:"enabled"`
		AdminEnabled bool           `json:"admin_enabled"`
		DisabledBy   string         `json:"disabled_by"`
		Payload      map[string]any `json:"payload"`
	}
	if code := owner.do("PUT", "/api/v1/admin/telemetry", map[string]any{"enabled": false}, &st); code != 200 || st.AdminEnabled || st.Enabled {
		t.Fatalf("owner switch off: %d %+v", code, st)
	}
	if st.DisabledBy != "admin" && st.DisabledBy != "FLUTICS_TELEMETRY" && st.DisabledBy != "DO_NOT_TRACK" {
		t.Fatalf("disabled_by %q", st.DisabledBy)
	}
	if st.Payload["installation_id"] == nil || st.Payload["counts"] == nil {
		t.Fatalf("payload %v", st.Payload)
	}
	owner.do("PUT", "/api/v1/admin/telemetry", map[string]any{"enabled": true}, &st)
	if !st.AdminEnabled {
		t.Fatal("switch back on")
	}
	var cl map[string]any
	if code := owner.do("GET", "/api/v1/admin/cluster", nil, &cl); code != 200 {
		t.Fatalf("cluster %d", code)
	}
}

// Two server instances with the Postgres limiter share the sign-in limit
// (10/min per client IP): alternating between them, the 11th attempt fails.
func TestLoginRateLimitSharedAcrossInstances(t *testing.T) {
	e := setup(t)
	pool := e.svc.DB
	pool.Exec(ctx, `truncate flutics.rate_limits`)
	mk := func() *httptest.Server {
		mux := http.NewServeMux()
		srv := httptest.NewServer(mux)
		cfg := e.svc.Cfg
		cfg.DisableRateLimit = false
		cfg.PublicURL = srv.URL
		cfg.TrustedProxies, _ = config.ParseCIDRs("127.0.0.1")
		svc := core.New(pool, e.svc.Store, cfg)
		svc.Limiter.Backend = ratelimit.NewPostgres(pool)
		mux.Handle("/", New(svc).Handler())
		t.Cleanup(srv.Close)
		return srv
	}
	a, b := mk(), mk()
	try := func(srv *httptest.Server, ip string) int {
		r, _ := http.NewRequest("POST", srv.URL+"/api/v1/auth/login", strings.NewReader(`{"email":"member@t.test","password":"wrong-password"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", srv.URL)
		r.Header.Set("X-Forwarded-For", ip) // the "load balancer" is 127.0.0.1
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := 0; i < 10; i++ {
		srv := a
		if i%2 == 1 {
			srv = b
		}
		if st := try(srv, "198.51.100.7"); st != 401 {
			t.Fatalf("attempt %d: %d", i+1, st)
		}
	}
	// Token bucket refills one token every 6s; slow bcrypt logins can let an extra 401 through before 429.
	var limitedOn *httptest.Server
	for extra := 0; extra < 5; extra++ {
		i := 10 + extra
		srv := a
		if i%2 == 1 {
			srv = b
		}
		st := try(srv, "198.51.100.7")
		if st == 429 {
			limitedOn = srv
			break
		}
		if st != 401 {
			t.Fatalf("attempt %d across instances: %d, want 401 or 429", i+1, st)
		}
	}
	if limitedOn == nil {
		t.Fatal("no 429 within 15 login attempts across instances (shared budget should cap well below 20)")
	}
	other := a
	if limitedOn == a {
		other = b
	}
	if st := try(other, "198.51.100.7"); st != 429 {
		t.Fatalf("next attempt on other instance: %d, want 429", st)
	}
	// Another client behind the same load balancer is not affected.
	if st := try(a, "203.0.113.50"); st != 401 {
		t.Fatalf("other client: %d, want 401", st)
	}
}

// A storage change saved on one instance is applied on another via NOTIFY.
func TestStorageSettingPropagates(t *testing.T) {
	e := setup(t)
	pool := e.svc.DB
	pool.Exec(ctx, `delete from flutics.instance_settings`)
	storeB := storage.NewDynamic(&storage.Local{Dir: t.TempDir()})
	b := core.New(pool, storeB, e.svc.Cfg)
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	node := cluster.New(pool, "i-b", "test", nil)
	go node.Listen(lctx, pool, map[string]func(string){cluster.ChanSettings: func(k string) { b.OnSettingsChanged(lctx, k, node.Log) }})
	time.Sleep(200 * time.Millisecond) // listener up
	dir := t.TempDir()
	owner := e.login("owner")
	if st := owner.do("PUT", "/api/v1/admin/settings/storage", map[string]any{"config": map[string]any{"kind": "local", "path": dir}}, nil); st != 200 {
		t.Fatalf("save: %d", st)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(storeB.Describe(), dir) {
		if time.Now().After(deadline) {
			t.Fatalf("instance B still on %s", storeB.Describe())
		}
		time.Sleep(20 * time.Millisecond)
	}
	owner.do("DELETE", "/api/v1/admin/settings/storage", nil, nil)
}
