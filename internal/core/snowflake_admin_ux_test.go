package core

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

func mkOAuthAdminConn(t *testing.T, f *fixture, name string) *AdminConnectionInfo {
	t.Helper()
	c, err := f.s.CreateAdminConnection(context.Background(), f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{
			Name: name, Kind: "snowflake", Account: "acct", OAuthClientID: "cid", OAuthClientSecret: "sec",
			DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"},
		},
		Availability: "all",
	})
	must(t, err)
	return c
}

func TestAdminConnectionInfoHasRedirectURLAndSecret(t *testing.T) {
	f := setup(t)
	c := mkOAuthAdminConn(t, f, "redir")
	if !c.HasSecret {
		t.Fatal("client secret not stored on create")
	}
	if !strings.HasSuffix(c.OAuthRedirectURL, "/api/v1/auth/snowflake/callback") || c.OAuthRedirectURL != snowflakeOAuthRedirectURI(f.s.Cfg) {
		t.Fatalf("redirect=%q", c.OAuthRedirectURL)
	}
}

func TestAdminTestOAuthUserWithoutTokenExplainsConnect(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "needs_connect")
	_, err := f.s.TestAdminSnowflakeConnection(ctx, c.ID, f.owner.ID)
	e, ok := AsError(err)
	if !ok || e.Status != 401 || e.Code != "snowflake_auth_required" {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(e.Msg, "Connect & test") {
		t.Fatalf("msg=%q", e.Msg)
	}
	d, _ := e.Detail.(map[string]any)
	if u, _ := d["connect_url"].(string); u != "/api/v1/admin/connections/"+c.ID+"/oauth/start" {
		t.Fatalf("detail=%v", e.Detail)
	}
}

func TestUpdateAdminConnectionAppliesAvailability(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "avail_edit")
	if len(c.WorkspaceIDs) != 0 {
		t.Fatalf("ids=%v", c.WorkspaceIDs)
	}
	out, err := f.s.UpdateAdminConnection(ctx, c.ID, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Account: "acct", OAuthClientID: "cid", DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}},
		Availability:    "selected", WorkspaceIDs: []string{f.wsA.ID},
	})
	must(t, err)
	if out.Availability != "selected" || len(out.WorkspaceIDs) != 1 || out.WorkspaceIDs[0] != f.wsA.ID {
		t.Fatalf("availability=%q ids=%v", out.Availability, out.WorkspaceIDs)
	}
	if !out.HasSecret {
		t.Fatal("edit without a new secret dropped the stored secret")
	}
	// Omitting availability keeps the current selection.
	out, err = f.s.UpdateAdminConnection(ctx, c.ID, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Account: "acct", OAuthClientID: "cid", DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}},
	})
	must(t, err)
	if out.Availability != "selected" || len(out.WorkspaceIDs) != 1 {
		t.Fatalf("availability=%q ids=%v", out.Availability, out.WorkspaceIDs)
	}
	if _, err := f.s.UpdateAdminConnection(ctx, c.ID, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Account: "acct", OAuthClientID: "cid"}, Availability: "bogus",
	}); err == nil {
		t.Fatal("bogus availability accepted")
	}
}

func TestSnowflakeOAuthConnectOpenToWorkspaceMembers(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "members_conn")
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", "", nil))
	// alice is a plain wsA member with no group.
	st, err := f.s.SnowflakeOAuthStatus(ctx, f.alice.ID)
	must(t, err)
	if len(st) != 1 || st[0]["connection_id"] != c.ID {
		t.Fatalf("status=%v", st)
	}
	if _, err := f.s.SnowflakeOAuthStartURL(ctx, f.alice.ID, c.ID, "/"); err != nil {
		t.Fatalf("member start: %v", err)
	}
	// Group-only membership still works.
	if _, err := f.s.SnowflakeOAuthStartURL(ctx, f.carol.ID, c.ID, "/"); err != nil {
		t.Fatalf("group start: %v", err)
	}
	outsider, err := f.s.CreateUser(ctx, f.org, "outsider@t.test", "outsider", "password-123", "local", nil)
	must(t, err)
	st, err = f.s.SnowflakeOAuthStatus(ctx, outsider.ID)
	must(t, err)
	if len(st) != 0 {
		t.Fatalf("outsider status=%v", st)
	}
	_, err = f.s.SnowflakeOAuthStartURL(ctx, outsider.ID, c.ID, "/")
	if e, ok := AsError(err); !ok || e.Status != 403 {
		t.Fatalf("outsider start err=%v", err)
	}
}

func TestSnowflakeOAuthGroupGateControlsStatusAndConnect(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	g, err := f.s.CreateGroup(ctx, f.wsA.ID, "Analysts", "", "local", nil)
	must(t, err)
	c := mkOAuthAdminConn(t, f, "group_gated")
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", g.Slug, nil))

	st, err := f.s.SnowflakeOAuthStatus(ctx, f.alice.ID)
	must(t, err)
	if len(st) != 0 {
		t.Fatalf("ungrouped member sees gated connection: %v", st)
	}
	_, err = f.s.SnowflakeOAuthStartURL(ctx, f.alice.ID, c.ID, "/")
	if e, ok := AsError(err); !ok || e.Status != 403 {
		t.Fatalf("ungrouped member OAuth error=%v", err)
	}

	_, err = f.s.DB.Exec(ctx, `insert into meadow.group_members(group_id, user_id) values ($1,$2) on conflict do nothing`, g.ID, f.alice.ID)
	must(t, err)
	st, err = f.s.SnowflakeOAuthStatus(ctx, f.alice.ID)
	must(t, err)
	if len(st) != 1 || st[0]["connection_id"] != c.ID || st[0]["workspace"] == "" {
		t.Fatalf("gated member status=%v", st)
	}
	if _, err := f.s.SnowflakeOAuthStartURL(ctx, f.alice.ID, c.ID, "/"); err != nil {
		t.Fatalf("gated member start: %v", err)
	}
}

func TestEnableWorkspaceConnectionValidatesGrant(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "grant_validation")
	g, err := f.s.CreateGroup(ctx, f.wsA.ID, "Analysts", "", "local", nil)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update meadow.connections set allowed_roles = '{ANALYST}' where id = $1`, c.ID)
	must(t, err)

	for _, tc := range []struct {
		name  string
		group string
		roles []string
	}{
		{name: "unknown group", group: "missing"},
		{name: "invalid role", group: g.Slug, roles: []string{"BAD ROLE"}},
		{name: "role outside instance allowlist", group: g.Slug, roles: []string{"OTHER"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", tc.group, tc.roles)
			if e, ok := AsError(err); !ok || e.Status != 400 {
				t.Fatalf("invalid grant error=%v, want 400", err)
			}
		})
	}
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", g.Slug, []string{"ANALYST"}))
}

func TestSnowflakeOAuthStatusCoversAllConnections(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "myconns")
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", "", nil))
	k, err := f.s.CreateAdminConnection(ctx, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Name: "myconns_svc", Kind: "snowflake", Account: "acct", OAuthClientID: "cid", DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}},
		Availability:    "all",
	})
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update meadow.connections set auth_method='keypair', service_user='SVC_LOAD', private_key_secret='vault-k', allowed_roles='{ANALYST}' where id=$1`, k.ID)
	must(t, err)
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, k.ID, "wh_svc", "", nil))

	byConn := map[string]map[string]any{}
	st, err := f.s.SnowflakeOAuthStatus(ctx, f.alice.ID)
	must(t, err)
	for _, r := range st {
		byConn[r["connection_id"].(string)] = r
	}
	if len(st) != 2 {
		t.Fatalf("status rows=%v", st)
	}
	if o := byConn[c.ID]; o["status"] != "not_connected" || o["connected"] != false || o["identity"] != "" || o["auth_method"] != "oauth_user" {
		t.Fatalf("oauth row=%v", o)
	}
	// Keypair connections run under the service identity; no user sign-in exists.
	if kp := byConn[k.ID]; kp["status"] != "not_required" || kp["identity"] != "SVC_LOAD" || kp["connected"] != false {
		t.Fatalf("keypair row=%v", kp)
	}
	must(t, f.s.putUserRefreshToken(ctx, f.alice.ID, c.ID, "rt", f.alice.ID))
	st, err = f.s.SnowflakeOAuthStatus(ctx, f.alice.ID)
	must(t, err)
	for _, r := range st {
		if r["connection_id"] == c.ID && (r["status"] != "connected" || r["connected"] != true || r["identity"] == "") {
			t.Fatalf("connected row=%v", r)
		}
	}
}

func TestSnowflakeOAuthReturnLandsOnWorkspaceSettings(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "ret_default")
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "wh", "", nil))
	if got := f.s.snowflakeSettingsReturn(ctx, f.carol.ID, c.ID, "account/my-connections"); got != "/w/ws-a/settings/account/my-connections" {
		t.Fatalf("group-member return=%q", got)
	}
	outsider, err := f.s.CreateUser(ctx, f.org, "no-workspace@t.test", "no-workspace", "password-123", "local", nil)
	must(t, err)
	if got := f.s.snowflakeSettingsReturn(ctx, outsider.ID, c.ID, "account/my-connections"); got != "" {
		t.Fatalf("outsider return=%q", got)
	}
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	// An unusable return_to (open redirect) must fall back to My connections
	// under a workspace path the shell can actually route.
	u, err := f.s.SnowflakeOAuthStartURL(ctx, f.alice.ID, c.ID, "//evil.test")
	must(t, err)
	pu, err := url.Parse(u)
	must(t, err)
	resp, err := http.Get(u)
	must(t, err)
	resp.Body.Close()
	ret, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.alice.ID, "code", pu.Query().Get("state"))
	must(t, err)
	if ret != "/w/ws-a/settings/account/my-connections" {
		t.Fatalf("user return=%q", ret)
	}
	// The instance-admin connect-and-test default returns to instance settings.
	_, err = f.s.DB.Exec(ctx, `update meadow.users set is_instance_admin = true where id = $1`, f.owner.ID)
	must(t, err)
	u, err = f.s.SnowflakeAdminOAuthStartURL(ctx, f.owner.ID, c.ID, "")
	must(t, err)
	pu, err = url.Parse(u)
	must(t, err)
	resp, err = http.Get(u)
	must(t, err)
	resp.Body.Close()
	ret, err = f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", pu.Query().Get("state"))
	must(t, err)
	if ret != "/w/ws-a/settings/instance/connections" {
		t.Fatalf("admin return=%q", ret)
	}
}

type fakeSFExec struct {
	last snowflake.Statement
	res  *snowflake.Result
}

func (x *fakeSFExec) Execute(_ context.Context, _ string, a snowflake.Auth, st snowflake.Statement) (*snowflake.Result, error) {
	if _, _, err := a.Header(context.Background()); err != nil {
		return nil, err
	}
	x.last = st
	return x.res, nil
}

func TestListAdminConnectionWarehouses(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "wh_list")
	if _, err := f.s.ListAdminConnectionWarehouses(ctx, c.ID, f.owner.ID); err == nil {
		t.Fatal("expected snowflake_auth_required before connecting")
	}
	must(t, f.s.putUserRefreshToken(ctx, f.owner.ID, c.ID, "rt", f.owner.ID))
	_, err := f.s.sfOAuthTokens.Token(ctx, snowflake.OAuthCacheKey(f.owner.ID, c.ID), func(context.Context) (string, time.Time, error) {
		return "tok", time.Now().Add(time.Hour), nil
	})
	must(t, err)
	fx := &fakeSFExec{res: &snowflake.Result{
		Columns: []snowflake.Column{{Name: "created_on"}, {Name: "name"}, {Name: "state"}},
		Rows:    [][]any{{"x", "COMPUTE_WH", "STARTED"}, {"x", "ETL_WH", "SUSPENDED"}, {"x", nil, ""}},
	}}
	f.s.sfExec = fx
	names, err := f.s.ListAdminConnectionWarehouses(ctx, c.ID, f.owner.ID)
	must(t, err)
	if strings.Join(names, ",") != "COMPUTE_WH,ETL_WH" || !strings.EqualFold(fx.last.SQL, "show warehouses") {
		t.Fatalf("names=%v sql=%q", names, fx.last.SQL)
	}
}

func TestAdminConnectionSecretReadBackAfterRotation(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "rotate")
	var ref string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id=$1`, c.ID).Scan(&ref))
	got, err := f.s.loadConnectionOAuthSecret(ctx, c.ID, ref)
	must(t, err)
	if got != "sec" {
		t.Fatal("stored secret not read back")
	}
	_, err = f.s.UpdateAdminConnection(ctx, c.ID, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Account: "acct", OAuthClientID: "cid", OAuthClientSecret: "sec2", DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}},
	})
	must(t, err)
	var ref2 string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id=$1`, c.ID).Scan(&ref2))
	got, err = f.s.loadConnectionOAuthSecret(ctx, c.ID, ref2)
	must(t, err)
	if ref2 != ref || got != "sec2" {
		t.Fatal("rotated secret not read back from the same vault name")
	}
}

func TestSnowflakeOAuthStateIsURLSafeASCII(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "state_ascii")
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "sa", "", nil))
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	u, err := f.s.SnowflakeOAuthStartURL(ctx, f.alice.ID, c.ID, "/back")
	must(t, err)
	pu, err := url.Parse(u)
	must(t, err)
	st := pu.Query().Get("state")
	if st == "" || strings.Trim(st, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		t.Fatalf("state is not base64url: %q", st)
	}
	resp, err := http.Get(u)
	must(t, err)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("authorize status %d", resp.StatusCode)
	}
	ret, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.alice.ID, "code", st)
	must(t, err)
	if ret != "/back" {
		t.Fatalf("return=%q", ret)
	}
}

func TestAdminConnectAndTestNeedsNoWorkspace(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "admin_ct") // not enabled in any workspace
	outsider, err := f.s.CreateUser(ctx, f.org, "admin2@t.test", "admin2", "password-123", "local", nil)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update meadow.users set is_instance_admin = (id = $1) where id in ($1,$2)`, outsider.ID, f.alice.ID)
	must(t, err)
	// Without a token the instance test points at the admin connect route.
	_, err = f.s.TestAdminSnowflakeConnection(ctx, c.ID, outsider.ID)
	e, ok := AsError(err)
	if !ok || e.Code != "snowflake_auth_required" {
		t.Fatalf("err=%v", err)
	}
	if d, _ := e.Detail.(map[string]any); d["connect_url"] != "/api/v1/admin/connections/"+c.ID+"/oauth/start" {
		t.Fatalf("detail=%v", e.Detail)
	}
	if _, err := f.s.SnowflakeOAuthStartURL(ctx, outsider.ID, c.ID, "/"); err == nil {
		t.Fatal("user start should still require workspace access")
	}
	if _, err := f.s.SnowflakeAdminOAuthStartURL(ctx, f.alice.ID, c.ID, ""); err == nil {
		t.Fatal("non-admin admin start accepted")
	}
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	u, err := f.s.SnowflakeAdminOAuthStartURL(ctx, outsider.ID, c.ID, "/w/a/settings/instance/connections?sf_connected="+c.ID)
	must(t, err)
	pu, _ := url.Parse(u)
	q := pu.Query()
	if pu.Path != "/oauth/authorize" || q.Get("response_type") != "code" || q.Get("client_id") != "cid" ||
		q.Get("redirect_uri") != snowflakeOAuthRedirectURI(f.s.Cfg) || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorize url=%s", u)
	}
	resp, err := http.Get(u)
	must(t, err)
	resp.Body.Close()
	ret, err := f.s.CompleteSnowflakeOAuthCallback(ctx, outsider.ID, "code", q.Get("state"))
	must(t, err)
	if ret != "/w/a/settings/instance/connections?sf_connected="+c.ID {
		t.Fatalf("return=%q", ret)
	}
	out, err := f.s.TestAdminSnowflakeConnection(ctx, c.ID, outsider.ID)
	must(t, err)
	if out["ok"] != true || out["current_user"] != "42" || !strings.Contains(mock.Last.SQL, "CURRENT_USER()") {
		t.Fatalf("out=%v sql=%q", out, mock.Last.SQL)
	}
	// Admin status is re-checked at the callback.
	u, err = f.s.SnowflakeAdminOAuthStartURL(ctx, outsider.ID, c.ID, "")
	must(t, err)
	pu, _ = url.Parse(u)
	_, err = f.s.DB.Exec(ctx, `update meadow.users set is_instance_admin = false where id = $1`, outsider.ID)
	must(t, err)
	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, outsider.ID, "code", pu.Query().Get("state")); err == nil {
		t.Fatal("demoted admin completed admin connect")
	}
}

func TestNormalizeSnowflakeAccountAndHost(t *testing.T) {
	for in, want := range map[string]string{
		"myorg-myacct": "myorg-myacct", " https://MyOrg-MyAcct.snowflakecomputing.com/ ": "MyOrg-MyAcct",
		"xy12345.eu-central-1.snowflakecomputing.com": "xy12345.eu-central-1", "myorg-my_acct": "myorg-my_acct",
	} {
		if got := normalizeSnowflakeAccount(in); got != want {
			t.Fatalf("%q -> %q want %q", in, got, want)
		}
	}
	s := &Service{}
	if got := s.snowflakeBaseURL("MyOrg-My_Acct"); got != "https://myorg-my-acct.snowflakecomputing.com" {
		t.Fatal(got)
	}
}

func TestSnowflakeOAuthCallbackExchangeFailureExplains(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := mkOAuthAdminConn(t, f, "bad_exchange")
	_, err := f.s.DB.Exec(ctx, `update meadow.users set is_instance_admin = true where id = $1`, f.owner.ID)
	must(t, err)
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	u, err := f.s.SnowflakeAdminOAuthStartURL(ctx, f.owner.ID, c.ID, "")
	must(t, err)
	pu, _ := url.Parse(u)
	resp, err := http.Get(u) // records the code challenge
	must(t, err)
	resp.Body.Close()
	// Tamper with the stored verifier so PKCE fails at the token endpoint.
	_, err = f.s.DB.Exec(ctx, `update meadow.snowflake_oauth_pending set code_verifier = 'wrong' where connection_id = $1`, c.ID)
	must(t, err)
	_, err = f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", pu.Query().Get("state"))
	e, ok := AsError(err)
	if !ok || e.Status != 502 || e.Code != "snowflake_oauth_failed" || !strings.Contains(e.Msg, "OAUTH_REDIRECT_URI") || !strings.Contains(e.Msg, "PKCE") {
		t.Fatalf("err=%v", err)
	}
}
