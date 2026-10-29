package vault

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/auth"
	"github.com/meadow-platform/meadow/internal/testdb"
)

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
