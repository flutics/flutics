package core

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/vault"
)

func TestDeleteAdminConnectionPurgesVault(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := AdminConnectionInput{
		ConnectionInput: ConnectionInput{
			Name: "purge_me", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "sec",
			DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"},
		},
		Availability: "all",
	}
	c, err := f.s.CreateAdminConnection(ctx, f.owner.ID, in)
	must(t, err)
	var oauthVault string
	must(t, f.s.DB.QueryRow(ctx, `select oauth_client_secret_secret from meadow.connections where id=$1`, c.ID).Scan(&oauthVault))
	must(t, f.s.putUserRefreshToken(ctx, f.owner.ID, c.ID, "rt-1", f.owner.ID))
	rtName := userSnowflakeRefreshVaultName(f.owner.ID, c.ID)
	must(t, f.s.DeleteAdminConnection(ctx, c.ID, f.owner.ID))
	if _, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, oauthVault); err == nil {
		t.Fatal("oauth secret still in vault")
	}
	if _, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "user", UserID: f.owner.ID}, rtName); err == nil {
		t.Fatal("refresh token still in vault")
	}
}

func TestDeleteAdminConnectionPreservesSharedPrivateKey(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	shared := "shared_sf_pk"
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	_, err := f.s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, shared, vault.PutInput{
		Value: pemBytes, Kind: "snowflake_private_key",
	})
	must(t, err)
	base := AdminConnectionInput{
		ConnectionInput: ConnectionInput{
			Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
			DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"},
		},
		AuthMethod: "keypair", ServiceUser: "SVC", PrivateKeySecret: shared, AllowedRoles: []string{"R"},
		Availability: "all",
	}
	aIn := base
	aIn.ConnectionInput.Name = "kp_a"
	a, err := f.s.CreateAdminConnection(ctx, f.owner.ID, aIn)
	must(t, err)
	bIn := base
	bIn.ConnectionInput.Name = "kp_b"
	b, err := f.s.CreateAdminConnection(ctx, f.owner.ID, bIn)
	must(t, err)
	must(t, f.s.DeleteAdminConnection(ctx, a.ID, f.owner.ID))
	if _, _, err := f.s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, shared); err != nil {
		t.Fatalf("shared key removed: %v", err)
	}
	var pk string
	must(t, f.s.DB.QueryRow(ctx, `select private_key_secret from meadow.connections where id=$1`, b.ID).Scan(&pk))
	if pk != shared {
		t.Fatalf("pk=%q", pk)
	}
}

func TestUpdateAdminConnectionInvalidatesOAuthCache(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	in := AdminConnectionInput{
		ConnectionInput: ConnectionInput{
			Name: "inv", Kind: "snowflake", Account: "acct", OAuthClientID: "c", OAuthClientSecret: "s",
			DefaultRole: "R", DefaultWarehouse: "WH", Warehouses: []string{"WH"},
		},
		Availability: "all",
	}
	c, err := f.s.CreateAdminConnection(ctx, f.owner.ID, in)
	must(t, err)
	key := snowflake.OAuthCacheKey(f.owner.ID, c.ID)
	var refreshes int
	_, err = f.s.sfOAuthTokens.Token(ctx, key, func(context.Context) (string, time.Time, error) {
		refreshes++
		return "tok", time.Now().Add(time.Hour), nil
	})
	must(t, err)
	if refreshes != 1 {
		t.Fatalf("refreshes=%d", refreshes)
	}
	_, err = f.s.UpdateAdminConnection(ctx, c.ID, f.owner.ID, AdminConnectionInput{
		ConnectionInput: ConnectionInput{Account: "acct2", OAuthClientID: "c"},
	})
	must(t, err)
	_, err = f.s.sfOAuthTokens.Token(ctx, key, func(context.Context) (string, time.Time, error) {
		refreshes++
		return "tok2", time.Now().Add(time.Hour), nil
	})
	must(t, err)
	if refreshes != 2 {
		t.Fatalf("refreshes after update=%d", refreshes)
	}
}
