package core

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestSnowflakeQueryKeypairE2E(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }

	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, "sf_test_key", vault.PutInput{
		Value: pemBytes, Kind: "snowflake_private_key",
	})
	must(t, err)

	in := ConnectionInput{
		Name: "analytics", Kind: "snowflake", Account: "acct", OAuthClientID: "cid", OAuthClientSecret: "sec",
		DefaultRole: "ANALYST", DefaultWarehouse: "WH", Warehouses: []string{"WH"},
	}
	c, err := f.s.CreateConnection(ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	var secretName string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id = $1`, c.ID).Scan(&secretName))
	if secretName == "" {
		t.Fatal("expected vault secret ref")
	}
	_, err = f.s.DB.Exec(ctx, `update meadow.connections set auth_method='keypair', service_user='SVC', private_key_secret='sf_test_key', allowed_roles='{ANALYST}' where id=$1`, c.ID)
	must(t, err)

	yaml := `manifest: 1
name: SF App
slug: sf-app
toolchain: "2026.10"
connections:
  - name: analytics
    kind: snowflake
queries:
  - id: q1
    connection: analytics
    sql: "select 1 as n"
    role: ANALYST
    warehouse: WH
`
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)})
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("sf-app"))
	must(t, err)
	id := &Identity{UserID: f.owner.ID, Email: f.owner.Email, Groups: []string{}}
	out, err := f.s.RunQuery(ctx, app.ID, "q1", map[string]any{}, id)
	must(t, err)
	if out.RowCount != 1 || mock.Last.SQL == "" {
		t.Fatalf("result %+v mock %+v", out, mock.Last)
	}
}

func TestMigrateConnectionOAuthSecretsToVault(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	enc, err := f.s.sealSecret("legacy-secret")
	must(t, err)
	var id string
	must(t, f.s.DB.QueryRow(ctx, `insert into meadow.connections(name, kind, account, oauth_client_id, oauth_client_secret_enc, auth_method)
		values ('leg','snowflake','acct','cid',$1,'oauth_user') returning id`, enc).Scan(&id))
	must(t, f.s.MigrateConnectionOAuthSecrets(ctx))
	var name string
	var encLeft []byte
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret, oauth_client_secret_enc from meadow.connections where id=$1`, id).Scan(&name, &encLeft))
	if name == "" || len(encLeft) > 0 {
		t.Fatalf("name=%q enc=%d", name, len(encLeft))
	}
	plain, err := f.s.loadConnectionOAuthSecret(ctx, id, name)
	must(t, err)
	if plain != "legacy-secret" {
		t.Fatalf("got %q", plain)
	}
}

func TestSnowflakeOAuthUserQueryE2E(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mock := sftest.New()
	t.Cleanup(mock.Close)
	f.s.SnowflakeBaseURL = func(string) string { return mock.HTTP.URL }

	in := ConnectionInput{Name: "oauthconn", Kind: "snowflake", Account: "acct", OAuthClientID: "cid", OAuthClientSecret: "sec",
		DefaultRole: "ANALYST", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := f.s.CreateConnection(ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	must(t, f.s.putUserRefreshToken(ctx, f.owner.ID, c.ID, "refresh-mock", f.owner.ID))

	yaml := `manifest: 1
name: SF OAuth App
slug: sf-oauth
toolchain: "2026.10"
connections:
  - name: oauthconn
    kind: snowflake
queries:
  - id: q1
    connection: oauthconn
    sql: "select 1"
    role: ANALYST
    warehouse: WH
`
	_, err = f.s.Publish(ctx, PublishInput{WorkspaceID: f.wsA.ID, ManifestYAML: []byte(yaml), Bundle: []byte("export default function App(){return null}"),
		ActorID: f.owner.ID, Perms: f.perms(t, f.owner, f.wsA)})
	must(t, err)
	app, err := f.s.appBySlugInWorkspace(ctx, WorkspaceID(f.wsA.ID), AppSlug("sf-oauth"))
	must(t, err)
	id := &Identity{UserID: f.owner.ID, Email: f.owner.Email, Kind: "internal", Groups: []string{}}
	out, err := f.s.RunQuery(ctx, app.ID, "q1", map[string]any{}, id)
	must(t, err)
	if out.RowCount != 1 {
		t.Fatalf("rows=%d", out.RowCount)
	}
}

func TestSnowflakeQueryRejectsAnonymous(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := ConnectionInput{Name: "xanon", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
		DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"}}
	c, err := f.s.CreateConnection(ctx, f.wsA.ID, f.owner.ID, in)
	must(t, err)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, WorkspaceSlug: "ws-a", Slug: "t", AppID: f.wsA.ID}
	cq := &manifest.CompiledQuery{Query: &manifest.Query{ID: "q", Connection: "xanon", Role: "R", Warehouse: "WH"}, SQL: "select 1"}
	_, err = f.s.runSnowflakeQuery(ctx, rt, cq, nil, AnonymousIdentity(), time.Now())
	var apiErr *Error
	if err == nil || !errors.As(err, &apiErr) || apiErr.Code != "snowflake_forbidden" {
		t.Fatalf("got %v", err)
	}
	_ = c
}
