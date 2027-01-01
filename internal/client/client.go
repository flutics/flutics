// Package client is the HTTP client used by the flutics CLI and MCP server.
package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/bundler"
)

// Config is persisted at ~/.config/flutics/config.json (mode 0600).
type Config struct {
	URL           string `json:"url"`
	Token         string `json:"token,omitempty"`
	TokenID       string `json:"token_id,omitempty"`
	Email         string `json:"email,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	OAuthClientID string `json:"oauth_client_id,omitempty"`
	RefreshToken  string `json:"refresh_token,omitempty"`
}

// ConfigPath honours FLUTICS_CONFIG_DIR and XDG_CONFIG_HOME.
func ConfigPath() string {
	if d := os.Getenv("FLUTICS_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "config.json")
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "flutics", "config.json")
}

// LoadConfig reads the config file and applies FLUTICS_URL / FLUTICS_TOKEN / FLUTICS_WORKSPACE.
func LoadConfig() *Config {
	c := &Config{URL: "http://localhost:8080"}
	if b, err := os.ReadFile(ConfigPath()); err == nil {
		json.Unmarshal(b, c)
	}
	if v := os.Getenv("FLUTICS_URL"); v != "" {
		c.URL = v
	}
	if v := os.Getenv("FLUTICS_TOKEN"); v != "" {
		c.Token = v
	}
	if v := os.Getenv("FLUTICS_WORKSPACE"); v != "" {
		c.Workspace = v
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c
}

func (c *Config) Save() error {
	p := ConfigPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, p); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(p, 0o600)
}

// loadConfigFile reads the on-disk config without FLUTICS_* env overrides.
func loadConfigFile() (*Config, error) {
	b, err := os.ReadFile(ConfigPath())
	if err != nil {
		return nil, err
	}
	c := &Config{URL: "http://localhost:8080"}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}

// Client talks to the Flutics API with a bearer token.
type Client struct {
	URL   string
	Token string
	HTTP  *http.Client
	cfg   *Config
}

func New(cfg *Config) *Client {
	return &Client{URL: cfg.URL, Token: cfg.Token, cfg: cfg, HTTP: &http.Client{Timeout: 2 * time.Minute}}
}

// APIError is a non-2xx response.
type APIError struct {
	Status int
	Msg    string
	Body   map[string]any
}

func (e *APIError) Error() string {
	code := ""
	if errObj, ok := e.Body["error"].(map[string]any); ok {
		code, _ = errObj["code"].(string)
	}
	if code != "" {
		return fmt.Sprintf("%s: %s (HTTP %d)", code, e.Msg, e.Status)
	}
	return fmt.Sprintf("%s (HTTP %d)", e.Msg, e.Status)
}

func (c *Client) do(req *http.Request, out any) error {
	return c.doOnce(req, out, true)
}

func (c *Client) doOnce(req *http.Request, out any, retry bool) error {
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("User-Agent", "flutics-cli")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode >= 300 {
		refreshInvalidGrant := false
		if retry && res.StatusCode == 401 && canRetryAfterRefresh(req) {
			switch err := c.tryRefresh(); {
			case err == nil:
				if req.GetBody != nil {
					body, err := req.GetBody()
					if err != nil {
						return err
					}
					req.Body = body
				}
				return c.doOnce(req, out, false)
			case isOAuthInvalidGrant(err):
				refreshInvalidGrant = true
			}
		}
		e := &APIError{Status: res.StatusCode, Msg: HumanAPIStatus(res.StatusCode)}
		if json.Unmarshal(b, &e.Body) == nil {
			if msg := DecodeAPIErrorMessage(e.Body); msg != "" {
				e.Msg = msg
			}
		}
		if res.StatusCode == 401 {
			if refreshInvalidGrant {
				e.Msg = "session expired or was revoked (run `flutics login`)"
			} else {
				e.Msg += " (run `flutics login` or `flutics login --token`)"
			}
		}
		return e
	}
	if out == nil {
		return nil
	}
	if p, ok := out.(*[]byte); ok {
		*p = b
		return nil
	}
	return json.Unmarshal(b, out)
}

func canRetryAfterRefresh(req *http.Request) bool {
	if req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return false
	}
	if req.URL != nil && strings.HasSuffix(req.URL.Path, "/oauth/token") {
		return false
	}
	return true
}

func isOAuthInvalidGrant(err error) bool {
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusBadRequest {
		return false
	}
	code, _ := ae.Body["error"].(string)
	return code == "invalid_grant"
}

// lockConfig serializes refresh across CLI/MCP processes: concurrent refreshes
// with one rotating refresh token would trip server reuse detection and revoke
// the session. shortcut: O_EXCL lockfile (portable, no new dependency); a lock
// older than 30s is treated as stale.
func lockConfig() (func(), error) {
	lock := ConfigPath() + ".lock"
	if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
		return nil, err
	}
	for i := 0; i < 100; i++ {
		f, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			f.Close()
			return func() { os.Remove(lock) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if st, serr := os.Stat(lock); serr == nil && time.Since(st.ModTime()) > 30*time.Second {
			os.Remove(lock)
			continue
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("config is locked by another flutics process")
}

func (c *Client) tryRefresh() error {
	if c.cfg == nil || c.cfg.RefreshToken == "" || c.cfg.OAuthClientID == "" {
		return errors.New("no refresh token")
	}
	unlock, err := lockConfig()
	if err != nil {
		return err
	}
	defer unlock()
	// Under the lock the file is the source of truth: honor a concurrent
	// logout/login (no refresh token) and adopt tokens another process rotated.
	disk, derr := loadConfigFile()
	if derr != nil {
		return derr
	}
	if disk.RefreshToken == "" || disk.OAuthClientID == "" {
		return errors.New("no refresh token")
	}
	if disk.RefreshToken != c.cfg.RefreshToken {
		c.Token, c.cfg.Token, c.cfg.RefreshToken = disk.Token, disk.Token, disk.RefreshToken
		return nil
	}
	access, refresh, err := c.RefreshOAuthAccessToken(c.cfg.OAuthClientID, c.cfg.RefreshToken)
	if err != nil {
		return err
	}
	c.Token, c.cfg.Token, c.cfg.RefreshToken = access, access, refresh
	disk.Token, disk.RefreshToken = access, refresh
	return disk.Save()
}

// Do sends a JSON request.
func (c *Client) Do(method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.URL+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.do(req, out)
}

// Login exchanges email/password for a personal access token.
func (c *Client) Login(email, password, workspace string) (token, tokenID string, user map[string]any, err error) {
	host, _ := os.Hostname()
	var out struct {
		Token string         `json:"token"`
		Info  map[string]any `json:"info"`
		User  map[string]any `json:"user"`
	}
	err = c.Do("POST", "/api/v1/auth/cli", map[string]any{"email": email, "password": password, "workspace": workspace, "name": "flutics CLI (" + host + ")"}, &out)
	if err != nil {
		return
	}
	id, _ := out.Info["id"].(string)
	return out.Token, id, out.User, nil
}

// ExchangeCLIAuthCode exchanges a browser authorization code for an unbound PAT.
func (c *Client) ExchangeCLIAuthCode(code, verifier string) (token, tokenID string, user map[string]any, err error) {
	var out struct {
		Token string         `json:"token"`
		Info  map[string]any `json:"info"`
		User  map[string]any `json:"user"`
	}
	err = c.Do("POST", "/api/v1/auth/cli/exchange", map[string]string{"code": code, "verifier": verifier}, &out)
	if err != nil {
		return
	}
	id, _ := out.Info["id"].(string)
	return out.Token, id, out.User, nil
}

func ws(w string) string { return "/api/v1/workspaces/" + url.PathEscape(w) }

func wApp(w string) string { return "/api/v1/w/" + url.PathEscape(w) + "/apps" }

func (c *Client) Me() (map[string]any, error) {
	var out map[string]any
	return out, c.Do("GET", "/api/v1/me", nil, &out)
}

func (c *Client) Workspaces() ([]map[string]any, error) {
	var out []map[string]any
	return out, c.Do("GET", "/api/v1/workspaces", nil, &out)
}

func (c *Client) Apps(w string) ([]map[string]any, error) {
	return c.AppsSearch(w, "")
}

// AppsSearch lists a workspace catalog, optionally filtered server-side by q.
func (c *Client) AppsSearch(w, query string) ([]map[string]any, error) {
	var out []map[string]any
	p := wApp(w)
	if query != "" {
		p += "?q=" + url.QueryEscape(query)
	}
	return out, c.Do("GET", p, nil, &out)
}

// Shared lists apps shared with the signed-in user, optionally filtered server-side.
func (c *Client) Shared(query string) ([]map[string]any, error) {
	var out []map[string]any
	p := "/api/v1/me/shared"
	if query != "" {
		p += "?q=" + url.QueryEscape(query)
	}
	return out, c.Do("GET", p, nil, &out)
}

func (c *Client) App(w, slug string) (map[string]any, error) {
	var out map[string]any
	return out, c.Do("GET", wApp(w)+"/"+url.PathEscape(slug), nil, &out)
}

// DeleteApp deletes an app and drops its schema and data.
func (c *Client) DeleteApp(w, slug string) error {
	return c.Do("DELETE", wApp(w)+"/"+url.PathEscape(slug), nil, nil)
}

func (c *Client) Call(w, slug, kind, id string, args map[string]any) (map[string]any, error) {
	var out map[string]any
	if args == nil {
		args = map[string]any{}
	}
	return out, c.Do("POST", wApp(w)+"/"+url.PathEscape(slug)+"/"+kind+"/"+url.PathEscape(id), map[string]any{"args": args}, &out)
}

func (c *Client) Validate(w string, manifest []byte) (map[string]any, error) {
	var out map[string]any
	return out, c.Do("POST", wApp(w)+"/validate", map[string]any{"manifest": string(manifest)}, &out)
}

// ApplyConfig applies a flutics.config.yaml document to a workspace or the instance.
func (c *Client) ApplyConfig(w, yamlText string, env map[string]string, dryRun, instance bool) (map[string]any, error) {
	path := "/api/v1/admin/config/apply"
	if !instance {
		path = ws(w) + "/config/apply"
	}
	body := map[string]any{"yaml": yamlText, "dry_run": dryRun}
	if len(env) > 0 {
		body["env"] = env
	}
	var out map[string]any
	return out, c.Do("POST", path, body, &out)
}

// ExportConfig returns the current workspace or instance state as a flutics/v1
// document, plus warnings for anything that could not be exported.
func (c *Client) ExportConfig(w string, instance bool) (string, []string, error) {
	path := "/api/v1/admin/config/export"
	if !instance {
		path = ws(w) + "/config/export"
	}
	var out struct {
		YAML     string   `json:"yaml"`
		Warnings []string `json:"warnings"`
	}
	err := c.Do("GET", path, nil, &out)
	return out.YAML, out.Warnings, err
}

type ServiceToken struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Scopes     []string `json:"scopes"`
	CreatedAt  string   `json:"created_at"`
	LastUsedAt string   `json:"last_used_at,omitempty"`
}

func (c *Client) CreateServiceToken(w, name string, scopes []string) (string, *ServiceToken, error) {
	var out struct {
		Token        string       `json:"token"`
		ServiceToken ServiceToken `json:"service_token"`
	}
	err := c.Do("POST", ws(w)+"/service-tokens", map[string]any{"name": name, "scopes": scopes}, &out)
	return out.Token, &out.ServiceToken, err
}

func (c *Client) ServiceTokens(w string) ([]ServiceToken, error) {
	var out []ServiceToken
	err := c.Do("GET", ws(w)+"/service-tokens", nil, &out)
	return out, err
}

func (c *Client) RevokeServiceToken(w, id string) error {
	return c.Do("DELETE", ws(w)+"/service-tokens/"+url.PathEscape(id), nil, nil)
}

func (c *Client) Schema() ([]byte, error) {
	req, _ := http.NewRequest("GET", c.URL+"/api/v1/manifest/schema", nil)
	var b []byte
	return b, c.do(req, &b)
}

// PublishOptions control a publish.
type PublishOptions struct {
	Force, DryRun, AllowRawSQL bool
	Trigger                    string
	GitSHA                     string
	GitRef                     string
	RepoURL                    string
	MarketplaceKid             string
	MarketplaceSignature       string
}

// Publish builds the app in dir (datasets need no bundle) and uploads it.
func (c *Client) Publish(w, dir string, o PublishOptions) (map[string]any, error) {
	man, err := os.ReadFile(filepath.Join(dir, "flutics.yaml"))
	if err != nil {
		return nil, fmt.Errorf("read flutics.yaml: %w", err)
	}
	var bundle []byte
	if _, err := bundler.Entry(dir); err == nil {
		if bundle, err = bundler.Build(dir, true); err != nil {
			return nil, err
		}
	}
	if o.GitSHA == "" {
		o.GitSHA, o.GitRef, o.RepoURL = GitInfo(dir)
	}
	return c.PublishBytes(w, man, bundle, o)
}

// PublishBytes publishes a manifest and an already built bundle (nil for none).
func (c *Client) PublishBytes(w string, man, bundle []byte, o PublishOptions) (map[string]any, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("manifest", "flutics.yaml")
	fw.Write(man)
	if bundle != nil {
		fw, _ = mw.CreateFormFile("bundle", "app.js")
		fw.Write(bundle)
	}
	for k, v := range map[string]string{"git_sha": o.GitSHA, "git_ref": o.GitRef, "repo_url": o.RepoURL, "trigger": o.Trigger} {
		if v != "" {
			mw.WriteField(k, v)
		}
	}
	if o.Force {
		mw.WriteField("force", "true")
	}
	if o.DryRun {
		mw.WriteField("dry_run", "true")
	}
	if o.AllowRawSQL {
		mw.WriteField("allow_raw_sql", "true")
	}
	if o.MarketplaceKid != "" {
		mw.WriteField("marketplace_kid", o.MarketplaceKid)
	}
	if o.MarketplaceSignature != "" {
		mw.WriteField("marketplace_signature", o.MarketplaceSignature)
	}
	mw.Close()
	req, err := http.NewRequest("POST", c.URL+wApp(w)+"/publish", &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var out map[string]any
	err = c.do(req, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Body != nil {
		if r, ok := ae.Body["result"].(map[string]any); ok {
			return r, err
		}
	}
	return out, err
}

// GitInfo returns HEAD sha, branch and origin URL when dir is in a git work tree.
func GitInfo(dir string) (sha, ref, repo string) {
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		b, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	sha = run("rev-parse", "HEAD")
	if sha == "" {
		return "", "", ""
	}
	ref = run("rev-parse", "--abbrev-ref", "HEAD")
	repo = run("remote", "get-url", "origin")
	return
}

// ImportCSV loads CSV text into one table of an app as the caller (RLS applies).
// mapping is CSV header -> column; key is an optional upsert column.
func (c *Client) ImportCSV(w, slug, table, csvText, key, action string, mapping map[string]string, dryRun, agent bool) (map[string]any, error) {
	q := url.Values{}
	if dryRun {
		q.Set("dry_run", "true")
	}
	if agent {
		q.Set("agent", "true")
	}
	if action != "" {
		q.Set("action", action)
	}
	if key != "" {
		q.Set("key", key)
	}
	if len(mapping) > 0 {
		b, _ := json.Marshal(mapping)
		q.Set("mapping", string(b))
	}
	req, err := http.NewRequest("POST", c.URL+wApp(w)+"/"+url.PathEscape(slug)+"/tables/"+url.PathEscape(table)+"/import?"+q.Encode(), strings.NewReader(csvText))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/csv")
	var out map[string]any
	return out, c.do(req, &out)
}

// ExportCSV returns a table (or a filtered view) as CSV text. query takes the
// export parameters: columns, f.<column>, q, sort, limit.
func (c *Client) ExportCSV(w, slug, table string, query url.Values) (string, error) {
	req, err := http.NewRequest("GET", c.URL+wApp(w)+"/"+url.PathEscape(slug)+"/tables/"+url.PathEscape(table)+"/export.csv?"+query.Encode(), nil)
	if err != nil {
		return "", err
	}
	var out []byte
	err = c.do(req, &out)
	return string(out), err
}

// SetDocument declares or replaces an app's PDF document template.
func (c *Client) SetDocument(w, slug, id, template, query, filename string) error {
	return c.Do("PUT", wApp(w)+"/"+url.PathEscape(slug)+"/documents/"+url.PathEscape(id),
		map[string]any{"template": template, "query": query, "filename": filename}, nil)
}

// RenderDocument renders a document as the signed-in user and returns a signed download URL.
func (c *Client) RenderDocument(w, slug, id string, args map[string]any) (map[string]any, error) {
	var out map[string]any
	err := c.Do("POST", wApp(w)+"/"+url.PathEscape(slug)+"/documents/"+url.PathEscape(id)+"/render", map[string]any{"args": args}, &out)
	return out, err
}
