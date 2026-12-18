package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

var ctx = context.Background()

type env struct {
	t       *testing.T
	svc     *core.Service
	server  *Server
	srv     *httptest.Server
	content *httptest.Server
	org     string
	wsA     *core.Workspace
	wsB     *core.Workspace
	users   map[string]*core.User
	host    string // default Host for clients; set to address a cell-mode org
}

const pw = "correct-horse-1"

var serverDBMu sync.Mutex

func scopedAppAPI(wsSlug, appSlug, suffix string) string {
	return "/api/v1/w/" + wsSlug + "/apps/" + appSlug + suffix
}

func setup(t *testing.T) *env {
	t.Helper()
	serverDBMu.Lock()
	t.Cleanup(func() { serverDBMu.Unlock() })
	pool, cfg, st := testdb.Open(t, "server")
	cfg.DisableRateLimit = true
	if dir := resolveToolchainDir(); dir != "" {
		cfg.ToolchainDir = dir
	} else {
		dir := t.TempDir()
		verDir := filepath.Join(dir, "2026.10")
		must(t, os.MkdirAll(verDir, 0o755))
		must(t, os.WriteFile(filepath.Join(verDir, "manifest.json"), []byte(`{"build_id":"testbuild"}`), 0o644))
		must(t, os.WriteFile(filepath.Join(verDir, "sdk.js"), []byte("export {};\n"), 0o644))
		must(t, os.WriteFile(filepath.Join(verDir, "host.js"), []byte("// host\n"), 0o644))
		must(t, os.WriteFile(filepath.Join(verDir, "host.css"), []byte("/* host */\n"), 0o644))
		cfg.ToolchainDir = dir
	}
	e := &env{t: t, users: map[string]*core.User{}}
	// Public URL is only known once the test server is up; build the service lazily.
	mux := http.NewServeMux()
	e.srv = httptest.NewServer(mux)
	e.content = httptest.NewServer(http.NotFoundHandler())
	cfg.PublicURL = e.srv.URL
	cfg.ContentURL = "http://content.test"
	cfg.InsecureCookies = true
	e.svc = core.New(pool, st, cfg)
	e.svc.Limiter.Disabled = true
	s := New(e.svc)
	e.server = s
	mux.Handle("/", s.Handler())
	e.content.Config.Handler = s.ContentHandler()
	t.Cleanup(func() { e.srv.Close(); e.content.Close() })

	org, err := e.svc.DefaultOrgID(ctx)
	must(t, err)
	e.org = org
	for _, n := range []string{"owner", "admin", "builder", "member", "viewer", "outsider"} {
		u, err := e.svc.CreateUser(ctx, org, n+"@t.test", n, pw, "local", nil)
		must(t, err)
		e.users[n] = u
	}
	e.wsA, err = e.svc.CreateWorkspace(ctx, org, "WS A", "ws-a", e.users["owner"].ID)
	must(t, err)
	e.wsB, err = e.svc.CreateWorkspace(ctx, org, "WS B", "ws-b", e.users["outsider"].ID)
	must(t, err)
	for n, role := range map[string]string{"admin": "Admin", "builder": "Builder", "member": "Member", "viewer": "Viewer"} {
		must(t, e.svc.AddMember(ctx, e.wsA.ID, e.users[n].ID, "local"))
		must(t, e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", e.users[n].ID, []string{e.svc.BuiltinRoleID(ctx, role)}))
	}
	yaml, err := os.ReadFile("testdata/fixture-crm/flutics.yaml")
	must(t, err)
	perms, _ := rbac.Effective(ctx, pool, e.users["owner"].ID, e.wsA.ID)
	_, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["owner"].ID, Perms: perms, Trigger: "test"})
	must(t, err)
	must(t, e.svc.EnsureInstanceAdmins(ctx))
	return e
}

func resolveToolchainDir() string {
	for _, rel := range []string{"../../web/dist-toolchain", "../web/dist-toolchain", "web/dist-toolchain"} {
		abs, err := filepath.Abs(rel)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(abs, "2026.10", "manifest.json")); err == nil {
			return abs
		}
	}
	return ""
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type client struct {
	e      *env
	hc     *http.Client
	csrf   string
	bearer string
	origin string
	host   string // set to address a cell-mode org
}

func (e *env) anon() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, origin: e.srv.URL, host: e.host}
}

func (e *env) login(name string) *client {
	c := e.anon()
	var out struct {
		CSRF string `json:"csrf_token"`
	}
	email := name + "@t.test"
	if strings.Contains(name, "@") {
		email = name
	}
	if st := c.do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": pw}, &out); st != 200 {
		e.t.Fatalf("login %s: %d", name, st)
	}
	c.csrf = out.CSRF
	return c
}

func (c *client) req(method, path string, body io.Reader, ctype string) *http.Response {
	r, _ := http.NewRequest(method, c.e.srv.URL+path, body)
	r.Host = c.host
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	if c.csrf != "" {
		r.Header.Set("X-CSRF-Token", c.csrf)
	}
	if c.origin != "" {
		r.Header.Set("Origin", c.origin)
	}
	if c.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	resp, err := c.hc.Do(r)
	if err != nil {
		c.e.t.Fatal(err)
	}
	return resp
}

func (c *client) do(method, path string, in any, out any) int {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	resp := c.req(method, path, body, "application/json")
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestEveryWorkspaceRouteDeclaresPermission(t *testing.T) {
	s := New(&core.Service{})
	for _, r := range s.Routes() {
		if strings.Contains(r.Path, "{ws}") && r.Perm == "" && !strings.HasPrefix(r.Path, "/api/v1/public/") {
			t.Errorf("%s %s has no permission", r.Method, r.Path)
		}
		if r.Auth == Public && !strings.HasPrefix(r.Path, "/api/v1/auth/") && !strings.HasPrefix(r.Path, "/api/v1/public/") &&
			!routeIntentionallyPublic(r) {
			t.Errorf("%s %s is public", r.Method, r.Path)
		}
		if strings.Contains(r.Path, "{ws}") && r.Perm == externalPerm && !strings.Contains(r.Perm, "|") {
			// external-only routes must not be the only permission on mixed internal routes
		}
		for _, p := range strings.Split(r.Perm, "|") {
			if p != "" && p != InstanceAdmin && p != externalPerm && !rbac.Valid(p) {
				t.Errorf("%s %s uses unknown permission %q", r.Method, r.Path, p)
			}
		}
	}
}

func TestRBACOverHTTP(t *testing.T) {
	e := setup(t)
	viewer, member, builder, admin := e.login("viewer"), e.login("member"), e.login("builder"), e.login("admin")
	base := "/api/v1/workspaces/ws-a"
	appBase := "/api/v1/w/ws-a/apps"

	if st := e.anon().do("GET", appBase, nil, nil); st != 401 {
		t.Fatalf("anonymous: want 401, got %d", st)
	}
	var apps []map[string]any
	if st := viewer.do("GET", appBase, nil, &apps); st != 200 || len(apps) != 1 {
		t.Fatalf("viewer list apps: %d %v", st, apps)
	}
	url, _ := apps[0]["url"].(string)
	if !strings.HasPrefix(url, e.srv.URL+"/w/ws-a/apps/") {
		t.Fatalf("app url: %q", url)
	}
	// Viewers can read but not run actions; members can.
	if st := viewer.do("POST", appBase+"/fixture-crm/queries/list_companies", map[string]any{}, nil); st != 200 {
		t.Fatalf("viewer query: %d", st)
	}
	createCo := map[string]any{"args": map[string]any{"name": "Initech", "domain": "initech.test"}}
	if st := viewer.do("POST", appBase+"/fixture-crm/actions/create_company", createCo, nil); st != 403 {
		t.Fatalf("viewer action: want 403, got %d", st)
	}
	if st := member.do("POST", appBase+"/fixture-crm/actions/create_company", createCo, nil); st != 200 {
		t.Fatalf("member action: %d", st)
	}
	// Directory administration.
	if st := member.do("POST", base+"/groups", map[string]any{"name": "Nope"}, nil); st != 403 {
		t.Fatalf("member create group: want 403, got %d", st)
	}
	var g core.Group
	if st := admin.do("POST", base+"/groups", map[string]any{"name": "Analysts", "members": []string{e.users["member"].ID}}, &g); st != 201 {
		t.Fatalf("admin create group: %d", st)
	}
	if st := builder.do("GET", base+"/users", nil, nil); st != 200 {
		t.Fatalf("builder list users: %d", st)
	}
	if st := builder.do("DELETE", base+"/users/"+e.users["member"].ID, nil, nil); st != 403 {
		t.Fatalf("builder remove user: want 403, got %d", st)
	}
	// Admins cannot hand out Owner (privilege escalation).
	owner := e.svc.BuiltinRoleID(ctx, "Owner")
	if st := admin.do("PUT", base+"/users/"+e.users["member"].ID+"/roles", map[string]any{"roles": []string{owner}}, nil); st != 403 {
		t.Fatalf("admin assigns owner: want 403, got %d", st)
	}
	if st := admin.do("PUT", base+"/groups/"+g.ID+"/roles", map[string]any{"roles": []string{e.svc.BuiltinRoleID(ctx, "Builder")}}, nil); st != 200 {
		t.Fatalf("admin binds builder to group: %d", st)
	}
	// Roles: viewers read, only workspace admins edit.
	if st := viewer.do("GET", base+"/roles", nil, nil); st != 200 {
		t.Fatalf("viewer roles: %d", st)
	}
	if st := builder.do("POST", base+"/roles", map[string]any{"name": "X", "permissions": []string{"apps:read"}}, nil); st != 403 {
		t.Fatalf("builder create role: want 403, got %d", st)
	}
	if st := admin.do("POST", base+"/roles", map[string]any{"name": "Auditor", "permissions": []string{"apps:read", "users:read"}}, nil); st != 201 {
		t.Fatalf("admin create role: %d", st)
	}
	// Publishing.
	if st := viewer.publish(base, "testdata/fixture-crm/flutics.yaml"); st != 403 {
		t.Fatalf("viewer publish: want 403, got %d", st)
	}
	if st := admin.publish(base, "testdata/fixture-crm/flutics.yaml"); st != 200 {
		t.Fatalf("admin republish: %d", st)
	}
	// Builders can delete only their own apps.
	if st := builder.do("DELETE", appBase+"/fixture-crm", nil, nil); st != 403 {
		t.Fatalf("builder delete other's app: want 403, got %d", st)
	}
	// Non-members don't see the workspace at all.
	if st := e.login("outsider").do("GET", appBase, nil, nil); st != 404 {
		t.Fatalf("outsider: want 404, got %d", st)
	}
	// SSO config is admin-only.
	if st := member.do("GET", base+"/sso", nil, nil); st != 403 {
		t.Fatalf("member sso: want 403, got %d", st)
	}
}

func (c *client) publish(base, path string) int {
	man, _ := os.ReadFile(path)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("manifest", string(man))
	fw, _ := mw.CreateFormFile("bundle", "app.js")
	fw.Write([]byte("export default function App(){return null}"))
	mw.Close()
	pub := strings.Replace(base, "/api/v1/workspaces/", "/api/v1/w/", 1) + "/apps/publish"
	resp := c.req("POST", pub, &buf, mw.FormDataContentType())
	resp.Body.Close()
	return resp.StatusCode
}

func TestCSRFAndOrigin(t *testing.T) {
	e := setup(t)
	c := e.login("member")
	body := map[string]any{"sidebar": []map[string]string{{"type": "page", "ref": "catalog"}}}
	csrf := c.csrf
	c.csrf = ""
	if st := c.do("PUT", "/api/v1/workspaces/ws-a/layout", body, nil); st != 403 {
		t.Fatalf("missing CSRF: want 403, got %d", st)
	}
	c.csrf = csrf
	c.origin = "https://evil.test"
	if st := c.do("PUT", "/api/v1/workspaces/ws-a/layout", body, nil); st != 403 {
		t.Fatalf("foreign origin: want 403, got %d", st)
	}
	c.origin = e.srv.URL
	var lay core.Layout
	if st := c.do("PUT", "/api/v1/workspaces/ws-a/layout", body, &lay); st != 200 || len(lay.Sidebar) != 1 {
		t.Fatalf("layout: %d %+v", st, lay)
	}
	// Login itself rejects cross-origin posts.
	a := e.anon()
	a.origin = "https://evil.test"
	if st := a.do("POST", "/api/v1/auth/login", map[string]string{"email": "member@t.test", "password": pw}, nil); st != 403 {
		t.Fatalf("cross-origin login: want 403, got %d", st)
	}
}

func TestPATSelfRevoke(t *testing.T) {
	e := setup(t)
	c := e.login("admin")
	var out struct{ Token string }
	if st := c.do("POST", "/api/v1/me/tokens", map[string]any{"name": "cli", "workspace": "ws-a", "scopes": []string{"*"}}, &out); st != 201 {
		t.Fatalf("create token: %d", st)
	}
	pat := e.anon()
	pat.bearer = out.Token
	if st := pat.do("DELETE", "/api/v1/me/tokens/current", nil, nil); st != 200 {
		t.Fatalf("self revoke: %d", st)
	}
	if st := pat.do("GET", "/api/v1/me", nil, nil); st != 401 {
		t.Fatalf("revoked pat: want 401, got %d", st)
	}
	if st := c.do("DELETE", "/api/v1/me/tokens/current", nil, nil); st != 403 {
		t.Fatalf("session cannot self-revoke: want 403, got %d", st)
	}
	var listed []map[string]any
	if st := c.do("POST", "/api/v1/me/tokens", map[string]any{"name": "victim", "scopes": []string{"*"}}, &out); st != 201 {
		t.Fatalf("victim token: %d", st)
	}
	var meta struct {
		ID string `json:"id"`
	}
	if st := c.do("GET", "/api/v1/me/tokens", nil, &listed); st != 200 {
		t.Fatalf("list tokens: %d", st)
	}
	for _, row := range listed {
		if row["name"] == "victim" {
			meta.ID, _ = row["id"].(string)
		}
	}
	member := e.login("member")
	if st := member.do("DELETE", "/api/v1/me/tokens/"+meta.ID, nil, nil); st != 404 {
		t.Fatalf("cross-user revoke: want 404, got %d", st)
	}
}

func TestAPITokensAreScoped(t *testing.T) {
	e := setup(t)
	c := e.login("admin")
	var out struct{ Token string }
	if st := c.do("POST", "/api/v1/me/tokens", map[string]any{"name": "ro", "workspace": "ws-a", "scopes": []string{"apps:read"}}, &out); st != 201 {
		t.Fatalf("create token: %d", st)
	}
	pat := e.anon()
	pat.bearer, pat.origin = out.Token, ""
	if st := pat.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 200 {
		t.Fatalf("pat read: %d", st)
	}
	if st := pat.do("POST", "/api/v1/workspaces/ws-a/groups", map[string]any{"name": "x"}, nil); st != 403 {
		t.Fatalf("pat beyond scope: want 403, got %d", st)
	}
	if st := pat.do("POST", "/api/v1/me/tokens", map[string]any{"name": "x"}, nil); st != 403 {
		t.Fatalf("pat minting tokens: want 403, got %d", st)
	}
	if st := pat.do("GET", "/api/v1/workspaces/ws-b/apps", nil, nil); st != 403 && st != 404 {
		t.Fatalf("pat other workspace: got %d", st)
	}
	pat.bearer = "flt_pat_bogus"
	if st := pat.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 401 {
		t.Fatalf("bogus token: want 401, got %d", st)
	}
}

func TestAppRuntimeTokens(t *testing.T) {
	e := setup(t)
	c := e.login("member")
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := c.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	rt := e.anon()
	rt.bearer, rt.origin = tok.Token, "http://content.test"
	var res core.Result
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{"args": map[string]any{"limit": 10}}, &res); st != 200 {
		t.Fatalf("rt query: %d", st)
	}
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/not_declared"), map[string]any{}, nil); st != 404 {
		t.Fatalf("undeclared query: want 404, got %d", st)
	}
	// App tokens cannot reach the platform API.
	if st := rt.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 401 && st != 403 {
		t.Fatalf("app token on platform API: got %d", st)
	}
	// CORS: the content origin may preflight runtime calls, others may not.
	pre := func(origin string) *http.Response {
		r, _ := http.NewRequest("OPTIONS", e.srv.URL+scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("Access-Control-Request-Method", "POST")
		resp, err := http.DefaultClient.Do(r)
		must(t, err)
		resp.Body.Close()
		return resp
	}
	if r := pre("http://content.test"); r.StatusCode != 204 || r.Header.Get("Access-Control-Allow-Origin") != "http://content.test" || r.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("content preflight: %d %v", r.StatusCode, r.Header)
	}
	if r := pre("https://evil.test"); r.StatusCode != 403 || r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("foreign preflight: %d", r.StatusCode)
	}
	// Losing membership invalidates outstanding app tokens immediately: member
	// removal bumps the workspace epoch, so the token fails signature/epoch
	// verification (401) instead of reaching the app-access check (403).
	must(t, e.svc.RemoveMember(ctx, e.wsA.ID, e.users["member"].ID))
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{}, nil); st != 401 {
		t.Fatalf("removed member: want 401 revoked, got %d", st)
	}
}

func TestContentOrigin(t *testing.T) {
	e := setup(t)
	resp, err := http.Get(e.content.URL + "/w/ws-a/apps/fixture-crm/")
	must(t, err)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(csp, "'nonce-") || !strings.Contains(csp, "frame-ancestors "+e.srv.URL) || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("host page: %d %s", resp.StatusCode, csp)
	}
	if !strings.Contains(csp, "media-src 'self' blob: "+e.srv.URL) {
		t.Fatalf("host page CSP missing media-src for signed playback: %s", csp)
	}
	body := string(b)
	if !strings.Contains(body, `"@flutics/sdk"`) || !strings.Contains(body, "/w/ws-a/apps/fixture-crm/v/1.4.2/app.js") {
		t.Fatalf("host page missing import map or bundle: %s", body)
	}
	if !strings.Contains(body, "/tc/2026.10/sdk.js?v=") {
		t.Fatalf("import map should version toolchain URLs: %s", body)
	}
	if resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("app host html cache: %s", resp.Header.Get("Cache-Control"))
	}
	v := body[strings.Index(body, "sdk.js?v=")+len("sdk.js?v="):]
	if i := strings.IndexAny(v, "\"&<"); i > 0 {
		v = v[:i]
	}
	if v == "" {
		t.Fatal("could not parse toolchain build id from host page")
	}
	resp, _ = http.Get(e.content.URL + "/tc/2026.10/sdk.js?v=" + v)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("versioned sdk.js: %d cache=%s", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	resp, _ = http.Get(e.content.URL + "/tc/2026.10/sdk.js")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("unversioned sdk.js: %d cache=%s", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	resp, _ = http.Get(e.content.URL + "/w/ws-a/apps/fixture-crm/v/1.4.2/app.js")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "export default") {
		t.Fatalf("bundle: %d", resp.StatusCode)
	}
	if resp, _ := http.Get(e.content.URL + "/tc/2026.10/..%2f..%2fetc%2fpasswd"); resp.StatusCode != 404 {
		t.Fatalf("toolchain traversal: %d", resp.StatusCode)
	}
	// The shell CSP only allows framing the content origin.
	resp, _ = http.Get(e.srv.URL + "/login")
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-src http://content.test") {
		t.Fatalf("shell CSP: %s", resp.Header.Get("Content-Security-Policy"))
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := setup(t)
	e.svc.Limiter.Disabled = false
	e.svc.Cfg.DisableRateLimit = false
	last := 0
	for i := 0; i < 12; i++ {
		last = e.anon().do("POST", "/api/v1/auth/login", map[string]string{"email": "member@t.test", "password": "wrong"}, nil)
	}
	if last != 429 {
		t.Fatalf("want 429 after repeated failures, got %d", last)
	}
}

func TestGitHook(t *testing.T) {
	e := setup(t)
	post := func(body, sig string) (int, map[string]any) {
		req, _ := http.NewRequest("POST", e.srv.URL+"/hooks/git", strings.NewReader(body))
		req.Header.Set("X-GitHub-Event", "push")
		if sig != "" {
			req.Header.Set("X-Hub-Signature-256", sig)
		}
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	body := `{"ref":"refs/heads/main","after":"abc123","repository":{"full_name":"acme/crm","clone_url":"https://github.com/acme/crm.git"}}`
	if st, _ := post(body, ""); st != 503 {
		t.Fatalf("unconfigured hook must 503, got %d", st)
	}
	e.svc.Cfg.GitWebhookSecret = "s3cret"
	if st, _ := post(body, "sha256=00"); st != 401 {
		t.Fatalf("bad signature must 401, got %d", st)
	}
	_, err := e.svc.DB.Exec(ctx, `update flutics.apps set repo_url = 'https://github.com/acme/crm' where workspace_id = $1 and slug = 'fixture-crm'`, e.wsA.ID)
	must(t, err)
	m := hmac.New(sha256.New, []byte("s3cret"))
	m.Write([]byte(body))
	st, out := post(body, "sha256="+hex.EncodeToString(m.Sum(nil)))
	if st != 202 || fmt.Sprint(out["queued"]) != "[fixture-crm]" {
		t.Fatalf("signed push must queue fixture-crm, got %d %v", st, out)
	}
	var n int
	e.svc.DB.QueryRow(ctx, `select count(*) from flutics.deploys where status = 'queued' and sha = 'abc123'`).Scan(&n)
	if n != 1 {
		t.Fatalf("expected one queued deploy, got %d", n)
	}
}
