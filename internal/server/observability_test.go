package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestRequestIDMiddleware(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "obs_reqid")
	cfg.DisableRateLimit = true
	svc := core.New(pool, st, cfg)
	s := New(svc)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	rec, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	rec.Body.Close()
	if id := rec.Header.Get("X-Request-Id"); id == "" {
		t.Fatal("missing generated X-Request-Id")
	}

	req, _ := http.NewRequest("GET", ts.URL+"/healthz", nil)
	req.Header.Set("X-Request-Id", "client-req-99")
	rec2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rec2.Body.Close()
	if rec2.Header.Get("X-Request-Id") != "client-req-99" {
		t.Fatalf("want echoed id, got %q", rec2.Header.Get("X-Request-Id"))
	}
}

func TestMetricsDisabledByDefault(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "obs_metrics_off")
	cfg.DisableRateLimit = true
	s := New(core.New(pool, st, cfg))
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	rec, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Body.Close()
	if rec.StatusCode != http.StatusNotFound {
		t.Fatalf("metrics status: %d", rec.StatusCode)
	}
}

func TestMetricsEnabledExposesSeries(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "obs_metrics_on")
	cfg.DisableRateLimit = true
	cfg.Metrics = true
	cfg.MetricsToken = "scrape-token"
	s := New(core.New(pool, st, cfg))
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	req, _ := http.NewRequest("GET", ts.URL+"/metrics", nil)
	rec, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if rec.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401 without token, got %d", rec.StatusCode)
	}
	rec.Body.Close()

	req, _ = http.NewRequest("GET", ts.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer scrape-token")
	rec, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Body.Close()
	if rec.StatusCode != http.StatusOK {
		t.Fatalf("metrics status: %d", rec.StatusCode)
	}
	body, _ := io.ReadAll(rec.Body)
	text := string(body)
	for _, name := range []string{
		"meadow_http_requests_total",
		"meadow_http_request_duration_seconds",
		"meadow_build_info",
		"meadow_ready",
		"meadow_db_pool_max_conns",
	} {
		if !strings.Contains(text, name) {
			t.Fatalf("missing metric %s in:\n%s", name, text)
		}
	}
}

func TestHTTPMetricsUseRouteTemplate(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "obs_route")
	cfg.DisableRateLimit = true
	cfg.Metrics = true
	s := New(core.New(pool, st, cfg))
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	rec, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	rec.Body.Close()

	req, _ := http.NewRequest("GET", ts.URL+"/metrics", nil)
	rec, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Body.Close()
	body, _ := io.ReadAll(rec.Body)
	if !strings.Contains(string(body), `route="GET /healthz"`) {
		t.Fatalf("expected route template label, got:\n%s", body)
	}
}
