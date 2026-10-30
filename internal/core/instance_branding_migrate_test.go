package core

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/meadow-platform/meadow/internal/storage"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestMigrateInstanceBrandingAssetsFrom172WorkspaceLogo(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "branding_mig")
	ctx := context.Background()
	s := New(pool, st, cfg)
	org, err := s.DefaultOrgID(ctx)
	must(t, err)
	owner, err := s.CreateUser(ctx, org, "owner@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := s.CreateWorkspace(ctx, org, "Main", "main", owner.ID)
	must(t, err)
	legacyKey := brandingAssetKey(ws.ID, "logo")
	must(t, s.Store.Put(ctx, legacyKey, []byte("PNGDATA"), "image/png"))
	raw, _ := json.Marshal(InstanceBranding{LogoKey: legacyKey, CompanyName: "Co"})
	_, err = s.DB.Exec(ctx, `insert into meadow.instance_settings(key, config, updated_at) values ($1,$2,now())`, SettingBranding, raw)
	must(t, err)
	must(t, s.MigrateInstanceBrandingAssets(ctx))
	b, err := s.GetInstanceBranding(ctx)
	must(t, err)
	if b.LogoKey != "branding/instance/logo" {
		t.Fatalf("logo_key=%q", b.LogoKey)
	}
	data, err := s.Store.Get(ctx, b.LogoKey)
	must(t, err)
	if string(data) != "PNGDATA" {
		t.Fatalf("data=%q", data)
	}
	logoURL, _ := s.ResolveInstanceBrandingPublicURLs(ctx, b)
	if logoURL != "/api/v1/public/branding/logo" {
		t.Fatalf("public logo url=%q", logoURL)
	}
}

func TestResolveInstanceBrandingPublicURLsOmitsMissingAsset(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "branding_pub")
	s := New(pool, storage.NewDynamic(&storage.Local{Dir: t.TempDir()}), cfg)
	ctx := context.Background()
	b := InstanceBranding{LogoKey: "branding/instance/logo"}
	logo, fav := s.ResolveInstanceBrandingPublicURLs(ctx, b)
	if logo != "" || fav != "" {
		t.Fatalf("expected empty urls, got logo=%q fav=%q", logo, fav)
	}
}
