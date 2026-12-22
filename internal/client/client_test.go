package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	return dir
}

func writeTestConfig(t *testing.T, cfg *Config) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(ConfigPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func configFileMode(t *testing.T) os.FileMode {
	t.Helper()
	fi, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestDeleteAppSendsDeleteToTheAppPath(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// EscapedPath, not Path: Path is already decoded, so it cannot show
		// whether the slug was escaped on the wire.
		gotMethod, gotPath, gotAuth = r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL, Token: "tok", HTTP: srv.Client()}
	if err := c.DeleteApp("my ws", "sales ops"); err != nil {
		t.Fatalf("DeleteApp: %v", err)
	}

	if gotMethod != "DELETE" {
		t.Errorf("method = %q, want DELETE", gotMethod)
	}
	// Slugs are escaped so a name with a slash or space cannot rewrite the path.
	if want := "/api/v1/w/my%20ws/apps/sales%20ops"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("authorization = %q, want %q", gotAuth, "Bearer tok")
	}
}

// A refused delete must surface the server's message, not just the status code:
// 403 here means "you can only delete apps you created", which is the whole
// reason the UI button was missing for the reporter.
func TestDeleteAppSurfacesTheServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "you can only delete apps you created"})
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL, HTTP: srv.Client()}
	err := c.DeleteApp("dev", "rap-manager")
	if err == nil {
		t.Fatal("expected an error for 403")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusForbidden {
		t.Errorf("status = %d, want 403", apiErr.Status)
	}
	if apiErr.Msg != "you can only delete apps you created" {
		t.Errorf("message = %q, want the server's message", apiErr.Msg)
	}
}

func TestDoRefreshesAndReplaysPOSTBody(t *testing.T) {
	testConfigDir(t)
	postBody := map[string]any{"args": map[string]any{"n": 1}}
	wantBodyBytes, _ := json.Marshal(postBody)
	cfg := &Config{
		URL:           "http://test.invalid",
		Token:         "access-expired",
		OAuthClientID: "cli-client",
		RefreshToken:  "refresh-valid",
	}
	writeTestConfig(t, cfg)

	var apiCalls int
	var replayedBody string
	var tokenRefreshHits int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			tokenRefreshHits++
			_ = r.ParseForm()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-new",
				"refresh_token": "refresh-new",
			})
		default:
			apiCalls++
			if apiCalls == 1 {
				if auth := r.Header.Get("Authorization"); auth != "Bearer access-expired" {
					t.Errorf("first auth = %q", auth)
				}
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if auth := r.Header.Get("Authorization"); auth != "Bearer access-new" {
				t.Errorf("retry auth = %q", auth)
			}
			b, _ := io.ReadAll(r.Body)
			replayedBody = string(b)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	cfg.URL = srv.URL
	c := New(cfg)
	var out map[string]any
	if err := c.Do("POST", "/api/v1/w/dev/apps/demo/actions/run/run", postBody, &out); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if apiCalls != 2 {
		t.Fatalf("api calls = %d, want 2", apiCalls)
	}
	if tokenRefreshHits != 1 {
		t.Fatalf("token refresh calls = %d, want 1", tokenRefreshHits)
	}
	if replayedBody != string(wantBodyBytes) {
		t.Fatalf("replayed body = %q, want %q", replayedBody, wantBodyBytes)
	}

	onDisk, err := loadConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Token != "access-new" || onDisk.RefreshToken != "refresh-new" {
		t.Fatalf("on-disk tokens = %#v, want new access and refresh", onDisk)
	}
	if c.Token != "access-new" {
		t.Fatalf("client token = %q, want access-new", c.Token)
	}
}

func TestDoInvalidGrantSurfacesLoginHintWithoutTokens(t *testing.T) {
	testConfigDir(t)
	cfg := &Config{
		URL:           "http://test.invalid",
		Token:         "access-expired",
		OAuthClientID: "cli-client",
		RefreshToken:  "refresh-revoked",
	}
	writeTestConfig(t, cfg)

	var tokenRefreshHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			tokenRefreshHits++
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	cfg.URL = srv.URL
	c := New(cfg)
	err := c.Do("POST", "/api/v1/w/dev/apps/demo/actions/run/run", map[string]any{"args": map[string]any{}}, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", apiErr.Status)
	}
	if !strings.Contains(apiErr.Msg, "flutics login") {
		t.Errorf("message = %q, want flutics login hint", apiErr.Msg)
	}
	errText := err.Error()
	for _, secret := range []string{"access-expired", "refresh-revoked", "cli-client"} {
		if strings.Contains(errText, secret) {
			t.Errorf("error leaks credential fragment %q: %s", secret, errText)
		}
	}
	if tokenRefreshHits != 1 {
		t.Fatalf("token refresh calls = %d, want exactly one", tokenRefreshHits)
	}
}

func TestConfigSaveKeepsMode0600(t *testing.T) {
	testConfigDir(t)
	cfg := &Config{
		URL:           "http://test.invalid",
		Token:         "access-expired",
		OAuthClientID: "cli-client",
		RefreshToken:  "refresh-valid",
	}
	writeTestConfig(t, cfg)
	if got := configFileMode(t); got != 0o600 {
		t.Fatalf("initial mode = %o, want 0600", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-new",
				"refresh_token": "refresh-new",
			})
		default:
			if r.Header.Get("Authorization") == "Bearer access-expired" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	cfg.URL = srv.URL
	c := New(cfg)
	if err := c.Do("GET", "/api/v1/me", nil, nil); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if got := configFileMode(t); got != 0o600 {
		t.Fatalf("after refresh mode = %o, want 0600", got)
	}

	if err := os.Chmod(ConfigPath(), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.Email = "cli@flutics.test"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if got := configFileMode(t); got != 0o600 {
		t.Fatalf("after Save over 0644 mode = %o, want 0600", got)
	}
}

func TestTryRefreshAdoptsNewerOnDiskTokens(t *testing.T) {
	testConfigDir(t)
	cfg := &Config{
		URL:           "http://test.invalid",
		Token:         "access-stale",
		OAuthClientID: "cli-client",
		RefreshToken:  "refresh-stale",
	}
	writeTestConfig(t, &Config{
		URL:           cfg.URL,
		Token:         "access-from-disk",
		OAuthClientID: cfg.OAuthClientID,
		RefreshToken:  "refresh-from-disk",
	})

	var tokenRefreshHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			tokenRefreshHits++
			t.Fatal("oauth/token should not be called when disk has newer tokens")
		default:
			if r.Header.Get("Authorization") == "Bearer access-stale" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if auth := r.Header.Get("Authorization"); auth != "Bearer access-from-disk" {
				t.Errorf("retry auth = %q", auth)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "u1"})
		}
	}))
	defer srv.Close()

	cfg.URL = srv.URL
	c := New(cfg)
	var out map[string]any
	if err := c.Do("GET", "/api/v1/me", nil, &out); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if tokenRefreshHits != 0 {
		t.Fatalf("token refresh calls = %d, want 0", tokenRefreshHits)
	}
	if c.Token != "access-from-disk" || c.cfg.RefreshToken != "refresh-from-disk" {
		t.Fatalf("client cfg after adopt = token %q refresh %q", c.Token, c.cfg.RefreshToken)
	}
}

func TestTryRefreshSkipsAfterConcurrentLogout(t *testing.T) {
	testConfigDir(t)
	writeTestConfig(t, &Config{URL: "http://test.invalid", Token: "pat"})
	c := New(&Config{URL: "http://test.invalid", Token: "old", OAuthClientID: "cli", RefreshToken: "r-old"})
	if err := c.tryRefresh(); err == nil {
		t.Fatal("refresh must not run after logout/login cleared the refresh token")
	}
	if disk, _ := loadConfigFile(); disk.Token != "pat" || disk.RefreshToken != "" {
		t.Fatalf("disk credentials were overwritten: %+v", disk)
	}
}
