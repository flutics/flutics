package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/snowflake/sftest"
)

func TestSnowflakeOAuthCallbackMatrix(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := ConnectionInput{Name: "mx", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := createConnection(f.s, ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.workspace_connections(workspace_id, connection_id, alias, enabled_by) values ($1,$2,'mx',$3) on conflict do nothing`, f.wsA.ID, c.ID, f.owner.ID)
	must(t, err)
	var gid string
	must(t, f.s.DB.QueryRow(ctx, `select id from flutics.groups where workspace_id=$1 limit 1`, f.wsA.ID).Scan(&gid))
	_, err = f.s.DB.Exec(ctx, `insert into flutics.group_members(group_id, user_id) values ($1,$2) on conflict do nothing`, gid, f.owner.ID)
	must(t, err)

	countTokens := func() int {
		var n int
		must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.snowflake_user_oauth where user_id=$1`, f.owner.ID).Scan(&n))
		return n
	}

	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", "not-sealed"); err == nil {
		t.Fatal("forged state")
	}
	if countTokens() > 0 {
		t.Fatal("token stored on forged state")
	}

	u, err := f.s.SnowflakeOAuthStartURL(ctx, f.owner.ID, c.ID, "/ok")
	must(t, err)
	_ = u
	var sealed string
	must(t, f.s.DB.QueryRow(ctx, `select code_verifier from flutics.snowflake_oauth_pending where user_id=$1 and connection_id=$2`, f.owner.ID, c.ID).Scan(new(string)))
	// grab state from last start - re-run start to get sealed in URL is hard; build state manually
	st := snowflakeOAuthState{UserID: f.owner.ID, ConnectionID: c.ID, ReturnTo: "/ok", Exp: time.Now().Add(10 * time.Minute).Unix(), Nonce: "n1"}
	raw, _ := json.Marshal(st)
	sealedBytes, err := f.s.Ring().Seal(raw)
	must(t, err)
	sealed = string(sealedBytes)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.snowflake_oauth_pending(nonce,user_id,connection_id,code_verifier,return_to,exp) values ('n1',$1,$2,'ver','/ok',now()+ interval '10 minutes')`, f.owner.ID, c.ID)
	must(t, err)
	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.alice.ID, "code", sealed); err == nil {
		t.Fatal("other user")
	}

	st2 := snowflakeOAuthState{UserID: f.owner.ID, ConnectionID: c.ID, ReturnTo: "/ok", Exp: time.Now().Add(-time.Minute).Unix(), Nonce: "n2"}
	raw2, _ := json.Marshal(st2)
	sealed2, _ := f.s.Ring().Seal(raw2)
	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", string(sealed2)); err == nil {
		t.Fatal("expired state")
	}

	st3 := snowflakeOAuthState{UserID: f.owner.ID, ConnectionID: c.ID, ReturnTo: "/ok", Exp: time.Now().Add(10 * time.Minute).Unix(), Nonce: "n3"}
	raw3, _ := json.Marshal(st3)
	sealed3, _ := f.s.Ring().Seal(raw3)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.snowflake_oauth_pending(nonce,user_id,connection_id,code_verifier,return_to,exp) values ('n3',$1,$2,'good-ver','/ok',now()+ interval '10 minutes')`, f.owner.ID, c.ID)
	must(t, err)
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", string(sealed3)); err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if countTokens() != 1 {
		t.Fatal("expected one stored refresh token")
	}
	_, err = f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", string(sealed3))
	if err == nil {
		t.Fatal("replayed nonce")
	}

	st4 := snowflakeOAuthState{UserID: f.owner.ID, ConnectionID: c.ID, ReturnTo: "/ok", Exp: time.Now().Add(10 * time.Minute).Unix(), Nonce: "n4"}
	raw4, _ := json.Marshal(st4)
	sealed4, _ := f.s.Ring().Seal(raw4)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.snowflake_oauth_pending(nonce,user_id,connection_id,code_verifier,return_to,exp) values ('n4',$1,$2,'wrong','/ok',now()+ interval '10 minutes')`, f.owner.ID, c.ID)
	must(t, err)
	if _, err := f.s.CompleteSnowflakeOAuthCallback(ctx, f.owner.ID, "code", string(sealed4)); err == nil {
		t.Fatal("wrong pkce")
	}
	if countTokens() != 1 {
		t.Fatal("stored extra token on failed callback")
	}
}

func TestPublishRejectsKeypairExternal(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := ConnectionInput{Name: "kp", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := createConnection(f.s, ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.connections set auth_method='keypair', service_user='SVC', private_key_secret='missing', allowed_roles='{R}' where id=$1`, c.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.workspace_connections(workspace_id, connection_id, alias, enabled_by) values ($1,$2,'kp',$3) on conflict do nothing`, f.wsA.ID, c.ID, f.owner.ID)
	must(t, err)
	yaml := `manifest: 1
name: X
slug: x-kp
toolchain: "2026.10"
connections:
  - name: kp
    kind: snowflake
queries:
  - id: q1
    connection: kp
    sql: select 1
    role: R
    warehouse: WH
    allow_external: true
`
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)})
	if err == nil || !strings.Contains(err.Error(), "allow_external") {
		t.Fatalf("got %v", err)
	}
}

func TestPublishRejectsKeypairRoleNotAllowed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := ConnectionInput{Name: "kp2", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := createConnection(f.s, ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.connections set auth_method='keypair', service_user='SVC', private_key_secret='missing', allowed_roles='{R}' where id=$1`, c.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.workspace_connections(workspace_id, connection_id, alias, enabled_by) values ($1,$2,'kp2',$3) on conflict do nothing`, f.wsA.ID, c.ID, f.owner.ID)
	must(t, err)
	yaml := `manifest: 1
name: X
slug: x-kp2
toolchain: "2026.10"
connections:
  - name: kp2
    kind: snowflake
queries:
  - id: q1
    connection: kp2
    sql: select 1
    role: OTHER
    warehouse: WH
`
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)})
	if err == nil || !strings.Contains(err.Error(), "allowed_roles") {
		t.Fatalf("got %v", err)
	}
}

func TestRevokeAvailabilityBlocksQuery(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }
	in := ConnectionInput{Name: "av", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := f.s.CreateAdminConnection(ctx, f.owner.ID, AdminConnectionInput{ConnectionInput: in, Availability: "selected", WorkspaceIDs: []string{f.wsA.ID}})
	must(t, err)
	must(t, f.s.EnableWorkspaceConnection(ctx, f.wsA.ID, f.owner.ID, c.ID, "av", "", nil))
	_, err = f.s.DB.Exec(ctx, `delete from flutics.connection_availability where connection_id=$1`, c.ID)
	must(t, err)
	_, err = f.s.loadSnowflakeGrant(ctx, f.wsA.ID, "av")
	if err == nil || !strings.Contains(err.Error(), "connection_not_enabled") {
		t.Fatalf("got %v", err)
	}
}
