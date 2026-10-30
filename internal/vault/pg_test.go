package vault

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func mustInsertWorkspace(t *testing.T, pool *pgxpool.Pool, ctx context.Context, id string) {
	t.Helper()
	var org string
	if err := pool.QueryRow(ctx, `insert into meadow.orgs(slug, name) values ('vault-org','Vault Org') returning id::text`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `insert into meadow.workspaces(id, org_id, slug, name) values ($1,$2,'vault-ws','Vault WS')`, id, org); err != nil {
		t.Fatal(err)
	}
}

func TestVaultPutValueKeepsKindAndDescription(t *testing.T) {
	pool, _, _ := testdb.Open(t, "vault_meta")
	ctx := context.Background()
	v := &PG{DB: pool, Ring: func() auth.KeyRing { return auth.NewKeyRing("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "") }}
	ws := "00000000-0000-0000-0000-000000000101"
	mustInsertWorkspace(t, pool, ctx, ws)
	scope := Scope{Kind: "workspace", WorkspaceID: ws}
	m, err := v.Put(ctx, scope, "k1", PutInput{Value: []byte("one"), Kind: "api_key", Description: "desc"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Kind != "api_key" || m.Description != "desc" {
		t.Fatalf("initial meta %+v", m)
	}
	m2, err := v.Put(ctx, scope, "k1", PutInput{Value: []byte("two")})
	if err != nil {
		t.Fatal(err)
	}
	if m2.Kind != "api_key" || m2.Description != "desc" {
		t.Fatalf("after value replace %+v", m2)
	}
	empty := ""
	m3, err := v.UpdateMeta(ctx, scope, "k1", MetaPatchInput{Description: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if m3.Description != "" {
		t.Fatalf("expected cleared description, got %q", m3.Description)
	}
}

func TestVaultPutGetListDelete(t *testing.T) {
	pool, _, _ := testdb.Open(t, "vault")
	ctx := context.Background()
	v := &PG{DB: pool, Ring: func() auth.KeyRing { return auth.NewKeyRing("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "") }}
	m, err := v.Put(ctx, Scope{Kind: "instance"}, "api_key", PutInput{Value: []byte("sekret"), Description: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if m.ByteLen != 6 || m.Version != 1 {
		t.Fatalf("meta %+v", m)
	}
	plain, _, err := v.Get(ctx, Scope{Kind: "instance"}, "api_key")
	if err != nil || string(plain) != "sekret" {
		t.Fatalf("get: %v", err)
	}
	list, err := v.List(ctx, Scope{Kind: "instance"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v len=%d", err, len(list))
	}
	if err := v.Delete(ctx, Scope{Kind: "instance"}, "api_key"); err != nil {
		t.Fatal(err)
	}
}
