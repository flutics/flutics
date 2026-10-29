package core

import (
	"context"
	"testing"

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
