package server

import (
	"context"
	"crypto/ed25519"
	"net/url"
	"testing"

	"github.com/flutics/flutics/internal/marketplace"
)

type fakeMarketplace struct {
	keys *marketplace.KeySet
	priv ed25519.PrivateKey
	kid  string
	// optional overrides for auto-update tests
	listingVersion string
	manifestYAML   []byte
}

func (f *fakeMarketplace) ListListings(ctx context.Context, q url.Values) (marketplace.ListingsResult, error) {
	return marketplace.ListingsResult{Listings: []marketplace.ListingCard{
		{Publisher: "pub", Slug: "shop", Name: "Shop", LatestVersion: "1.0.0"},
	}}, nil
}

func (f *fakeMarketplace) GetListing(ctx context.Context, publisher, slug string) (marketplace.ListingDetail, error) {
	var d marketplace.ListingDetail
	d.Slug = "mp-shop"
	d.Name = "Shop"
	ver := "1.0.0"
	if f.listingVersion != "" {
		ver = f.listingVersion
	}
	d.Versions = []marketplace.VersionMeta{{Version: ver, Kid: f.kid}}
	return d, nil
}

var mpShopManifest = []byte(`manifest: 1
name: Shop
slug: mp-shop
version: 1.0.0
toolchain: "2026.10"
tables:
  items:
    columns:
      name: { type: text }
`)

func (f *fakeMarketplace) DownloadBundle(ctx context.Context, publisher, slug, version string) (marketplace.Bundle, error) {
	man := mpShopManifest
	if len(f.manifestYAML) > 0 {
		man = f.manifestYAML
	}
	bun := []byte("export default function App(){return null}")
	sha, sig := marketplace.SignTestBundle(f.priv, f.kid, man, bun)
	return marketplace.Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: f.kid}, nil
}

func (f *fakeMarketplace) Keys() *marketplace.KeySet { return f.keys }

func marketplaceFakeEnv(t *testing.T, signOK bool) (*env, *fakeMarketplace) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := marketplace.NewKeySet("http://127.0.0.1", nil)
	ks.SetKeysForTest(map[string]ed25519.PublicKey{"k1": priv.Public().(ed25519.PublicKey)})
	f := &fakeMarketplace{keys: ks, priv: priv, kid: "k1"}
	if !signOK {
		_, otherPriv, _ := ed25519.GenerateKey(nil)
		f.priv = otherPriv
	}
	e := setup(t)
	e.server.mpFake = f
	e.svc.Cfg.MarketplaceURL = "http://127.0.0.1"
	return e, f
}

func TestMarketplaceMemberForbidden(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	member := e.login("member")
	if st := member.do("GET", "/api/v1/org/marketplace/listings", nil, nil); st != 403 {
		t.Fatalf("member list: %d want 403", st)
	}
}

func TestMarketplaceMemberInstallForbidden(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	member := e.login("member")
	if st := member.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "shop", "workspace": "ws-a",
	}, nil); st != 403 {
		t.Fatalf("member install: %d want 403", st)
	}
}

func TestMarketplaceAdminList(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	var out map[string]any
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &out); st != 200 {
		t.Fatalf("admin list: %d", st)
	}
}

func TestMarketplaceInstallBadSignature(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, false)
	admin := e.login("admin")
	st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "shop", "workspace": "ws-a",
	}, nil)
	if st != 422 {
		t.Fatalf("bad sig install: %d want 422", st)
	}
	var versions int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.app_versions av
		join flutics.apps a on a.id = av.app_id where a.slug = 'mp-shop'`).Scan(&versions))
	if versions != 0 {
		t.Fatalf("mp-shop versions = %d want 0: a failed install must not publish", versions)
	}
}

func TestMarketplaceInstallOK(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "shop", "workspace": "ws-a",
	}, &res); st != 201 && st != 200 {
		t.Fatalf("install: %d %+v", st, res)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where w.slug = 'ws-a' and a.slug = 'mp-shop'`).Scan(&n))
	if n != 1 {
		t.Fatalf("expected mp-shop in ws-a, count=%d", n)
	}
}
