package core

import (
	"context"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestRegisterOAuthClientCellOrgVisible(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "oauth_dcr_org")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	ctx := org.WithContext(context.Background(), org.DefaultID)
	testdb.AssertNonSuperuser(t, pool, ctx)
	if err := s.PutOAuthConfig(ctx, "", OAuthConfig{DCREnabled: true}); err != nil {
		t.Fatal(err)
	}
	c, _, err := s.RegisterOAuthClient(ctx, "chat", []string{"https://chatgpt.com/aip/oauth/callback"}, "none")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetOAuthClient(ctx, c.ID); err != nil {
		t.Fatalf("client not visible after register: %v", err)
	}
}
