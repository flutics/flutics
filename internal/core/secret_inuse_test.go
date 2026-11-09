package core

import (
	"context"
	"testing"

	"github.com/meadow-platform/meadow/internal/vault"
)

// A secret referenced by a connection must not be deletable: the connection
// would keep working until its next query, then fail with no obvious cause.
func TestDeleteInstanceSecretBlockedByConnection(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "sf_client_secret"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, name, vault.PutInput{
		Value: []byte("client-secret"), Kind: "oauth_client_secret",
	})
	must(t, err)

	c := mkOAuthAdminConn(t, f, "in_use_conn")
	// Point the stored connection at the secret, as key-pair auth does.
	_, err = f.s.DB.Exec(ctx, `update meadow.connections set oauth_client_secret_secret = $1 where id = $2`, name, c.ID)
	must(t, err)

	err = f.s.DeleteInstanceSecret(ctx, name, f.owner.ID)
	if err == nil {
		t.Fatal("deleting a secret referenced by a connection must be refused")
	}
	e, ok := AsError(err)
	if !ok || e.Status != 409 {
		t.Fatalf("want 409, got %v", err)
	}
	d, _ := e.Detail.(map[string]any)
	users, _ := d["users"].([]string)
	found := false
	for _, u := range users {
		if u == "connection:in_use_conn" {
			found = true
		}
	}
	if !found {
		t.Fatalf("detail must name the connection, got %v", d["users"])
	}
}

// Unreferenced secrets still delete cleanly.
func TestDeleteInstanceSecretUnreferenced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "spare_secret"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, name, vault.PutInput{
		Value: []byte("v"), Kind: "generic",
	})
	must(t, err)
	must(t, f.s.DeleteInstanceSecret(ctx, name, f.owner.ID))
}

// An instance secret that a live app declares is resolvable by that app, so
// deleting it would break the app on its next use.
func TestDeleteInstanceSecretBlockedByLiveApp(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "shared_api_key"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, name, vault.PutInput{
		Value: []byte("v"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	createAppWithManifest(t, f, "declares-instance", "secrets:\n  - name: "+name+"\n")

	err = f.s.DeleteInstanceSecret(ctx, name, f.owner.ID)
	if err == nil {
		t.Fatal("an instance secret declared by a live app must not be deletable")
	}
	e, ok := AsError(err)
	if !ok || e.Status != 409 {
		t.Fatalf("want 409, got %v", err)
	}
}

// A workspace secret with no users must delete: the usage query itself has to
// succeed, not report a false in-use or a 500.
func TestDeleteWorkspaceSecretUnreferenced(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	name := "ws_spare"
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: f.wsA.ID}, name, vault.PutInput{
		Value: []byte("v"), Kind: "generic", AppsMayUse: boolPtr(true),
	})
	must(t, err)
	must(t, f.s.DeleteWorkspaceSecret(ctx, f.wsA.ID, name, f.owner.ID))
}
