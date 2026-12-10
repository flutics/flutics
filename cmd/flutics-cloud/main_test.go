package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/ratelimit"
	"github.com/flutics/flutics/internal/telemetry/schema"
	"github.com/flutics/flutics/internal/testdb"
)

func newCloud(t *testing.T) (*cloud, *httptest.Server) {
	pool, _, _ := testdb.Open(t, "cloud")
	ctx := context.Background()
	pool.Exec(ctx, `drop schema if exists cloud cascade`)
	pool.Exec(ctx, `drop table if exists public.flutics_cloud_migrations`)
	if err := migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c := &cloud{db: pool, log: slog.Default(), admin: "admin-token", rl: &ratelimit.Postgres{DB: pool, Table: "cloud.rate_limits"}}
	srv := httptest.NewServer(c.handler())
	t.Cleanup(srv.Close)
	return c, srv
}

func ping(id string) schema.Ping {
	return schema.Ping{Schema: 1, InstallationID: id, Version: "0.4.0", GoVersion: "go1.24.4", OS: "linux", Arch: "amd64",
		Deployment: schema.Deployment{Container: "ecs", Instances: 3, Storage: "s3", RateLimit: "redis", Events: "postgres-outbox", Postgres: "17"},
		Counts:     schema.Counts{Workspaces: "1-9", Users: "10-99", Apps: "1-9", PublishedApps: "1-9", Queries24h: "100-999", Actions24h: "10-99"},
		Features:   schema.Features{SSO: true}}
}

func postPath(t *testing.T, srv *httptest.Server, path, body string) int {
	resp, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// post targets the canonical route; TestPingPaths also covers the legacy alias
// that older installs may still be pointed at.
func post(t *testing.T, srv *httptest.Server, body string) int {
	return postPath(t, srv, "/v1/ping", body)
}

func TestPingPaths(t *testing.T) {
	_, srv := newCloud(t)
	for i, path := range []string{"/v1/ping", "/v1/telemetry/ping"} {
		b, _ := json.Marshal(ping(fmt.Sprintf("6f1c1a4e-9a0b-4c55-8d2e-1f0a3b4c5d6%d", i)))
		if st := postPath(t, srv, path, string(b)); st != 202 {
			t.Fatalf("%s: %d", path, st)
		}
	}
}

func TestPingValidateStoreAndStats(t *testing.T) {
	c, srv := newCloud(t)
	id := "6f1c1a4e-9a0b-4c55-8d2e-1f0a3b4c5d6e"
	b, _ := json.Marshal(ping(id))
	if st := post(t, srv, string(b)); st != 202 {
		t.Fatalf("valid ping: %d", st)
	}
	// Invalid or unexpected payloads are rejected.
	bad := ping(id)
	bad.Counts.Users = "37"
	for name, body := range map[string]string{
		"not json":       "{",
		"exact count":    mustJSON(bad),
		"extra field":    strings.Replace(string(b), `"schema":1`, `"schema":1,"email":"a@b.c"`, 1),
		"wrong schema":   strings.Replace(string(b), `"schema":1`, `"schema":9`, 1),
		"bad install id": strings.Replace(string(b), id, "host-01.example.com", 1),
	} {
		if st := post(t, srv, body); st != 400 {
			t.Errorf("%s: %d", name, st)
		}
	}
	// Rate limit: 4 per hour per installation.
	codes := []int{}
	for i := 0; i < 4; i++ {
		codes = append(codes, post(t, srv, string(b)))
	}
	if codes[len(codes)-1] != 429 {
		t.Fatalf("rate limit codes %v", codes)
	}
	// Stats need the admin token.
	resp, _ := http.Get(srv.URL + "/v1/admin/stats")
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("stats without token: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/v1/admin/stats", nil)
	req.Header.Set("Authorization", "Bearer admin-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var stats struct {
		Installs, Active7d, Active30d int
		Versions                      []map[string]any
	}
	var raw map[string]any
	json.NewDecoder(resp.Body).Decode(&raw)
	resp.Body.Close()
	stats.Installs = int(raw["installs"].(float64))
	stats.Active7d = int(raw["active_7d"].(float64))
	if stats.Installs != 1 || stats.Active7d != 1 || fmt.Sprint(raw["versions"]) != "[map[n:1 version:0.4.0]]" {
		t.Fatalf("stats %v", raw)
	}
	var pings int
	c.db.QueryRow(context.Background(), `select count(*) from cloud.pings`).Scan(&pings)
	if pings < 2 {
		t.Fatalf("pings stored %d", pings)
	}
}

func TestLatestRelease(t *testing.T) {
	c, srv := newCloud(t)
	if err := setLatest(context.Background(), c.db, "0.5.0", "https://example.com/changelog#0.5.0", ""); err != nil {
		t.Fatal(err)
	}
	setLatest(context.Background(), c.db, "0.6.0", "https://example.com/changelog#0.6.0", "")
	resp, err := http.Get(srv.URL + "/v1/releases/latest")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if out["version"] != "0.6.0" || !strings.HasSuffix(out["changelog_url"].(string), "0.6.0") {
		t.Fatalf("latest %v", out)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
