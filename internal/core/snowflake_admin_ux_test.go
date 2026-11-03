package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/snowflake"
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
	if !strings.Contains(e.Msg, "My connections") {
		t.Fatalf("msg=%q", e.Msg)
	}
	d, _ := e.Detail.(map[string]any)
	if u, _ := d["connect_url"].(string); !strings.HasPrefix(u, "/api/v1/me/snowflake/connections/"+c.ID+"/oauth/start") {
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
