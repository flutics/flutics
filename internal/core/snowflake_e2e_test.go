package core

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestSnowflakeQueryKeypairE2E(t *testing.T) {
	f := setup(t)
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
	app, err := f.s.appBySlugInWorkspace(ctx, f.wsA.ID, "sf-app")
	must(t, err)
	id := &Identity{UserID: f.owner.ID, Email: f.owner.Email, Groups: []string{}}
	out, err := f.s.RunQuery(ctx, app.ID, "q1", map[string]any{}, id)
	must(t, err)
	if out.RowCount != 1 || mock.Last.SQL == "" {
		t.Fatalf("result %+v mock %+v", out, mock.Last)
	}
}
