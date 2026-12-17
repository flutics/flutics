package core

import (
	"context"
	"strings"
	"testing"
)

func TestSnowflakeOAuthStartIncludesPKCE(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := ConnectionInput{Name: "oauth_t", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := createConnection(f.s, ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.connections set auth_method='oauth_user' where id=$1`, c.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.workspace_connections(workspace_id, connection_id, alias, enabled_by) values ($1,$2,'oauth_t',$3)
		on conflict do nothing`, f.wsA.ID, c.ID, f.owner.ID)
	must(t, err)
	var gid string
	must(t, f.s.DB.QueryRow(ctx, `select id from flutics.groups where workspace_id=$1 limit 1`, f.wsA.ID).Scan(&gid))
	_, err = f.s.DB.Exec(ctx, `insert into flutics.group_members(group_id, user_id) values ($1,$2) on conflict do nothing`, gid, f.owner.ID)
	must(t, err)
	u, err := f.s.SnowflakeOAuthStartURL(ctx, f.owner.ID, c.ID, "//evil.com")
	must(t, err)
	if !strings.Contains(u, "code_challenge=") || !strings.Contains(u, "code_challenge_method=S256") {
		t.Fatalf("missing PKCE: %q", u)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.snowflake_oauth_pending where user_id=$1 and connection_id=$2`, f.owner.ID, c.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("pending rows=%d", n)
	}
}

func TestSafeRedirectBlocksOpenRedirect(t *testing.T) {
	if p := SafeRedirectPath("//evil.com"); p != "" {
		t.Fatalf("got %q", p)
	}
	if p := SafeRedirectPath("/\\evil.com"); p != "" {
		t.Fatalf("got %q", p)
	}
	if SafeRedirectPath("/ok/path") != "/ok/path" {
		t.Fatal("expected ok path")
	}
}
