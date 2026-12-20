package server

import (
	"context"
	"crypto/ed25519"
	"net/url"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/marketplace"
)

type fakeMarketplace struct {
	keys *marketplace.KeySet
	priv ed25519.PrivateKey
	kid  string
	// optional overrides for auto-update tests
	listingVersion string
	manifestYAML   []byte
	listings       []marketplace.ListingCard
}

func (f *fakeMarketplace) ListListings(ctx context.Context, q url.Values) (marketplace.ListingsResult, error) {
	if len(f.listings) > 0 {
		return marketplace.ListingsResult{Listings: f.listings}, nil
	}
	ver := "1.0.0"
	if f.listingVersion != "" {
		ver = f.listingVersion
	}
	return marketplace.ListingsResult{Listings: []marketplace.ListingCard{
		{Publisher: "pub", Slug: "mp-shop", Name: "Shop", LatestVersion: ver},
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

func TestMarketplaceInstallLeavesAppTablesEmpty(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
	app, err := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "mp-shop")
	must(t, err)
	schema, err := core.AppSchemaName(app.ID)
	must(t, err)
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from `+schema+`.items`).Scan(&n))
	if n != 0 {
		t.Fatalf("marketplace install seeded %d rows in items, want 0", n)
	}
}

func TestMarketplaceListInstallFlags(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}

	var list struct {
		Listings []marketplace.ListingCard `json:"listings"`
	}
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list.Listings) != 1 || !list.Listings[0].Installed || list.Listings[0].UpdateAvailable {
		t.Fatalf("after install: %+v want installed, no update", list.Listings)
	}

	f.listingVersion = "2.0.0"
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &list); st != 200 {
		t.Fatalf("list updated catalog: %d", st)
	}
	if !list.Listings[0].Installed || !list.Listings[0].UpdateAvailable {
		t.Fatalf("older install: %+v want installed + update_available", list.Listings)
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

func TestMarketplaceListInstallFlagsOtherPublisher(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
	ver := "1.0.0"
	if f.listingVersion != "" {
		ver = f.listingVersion
	}
	f.listings = []marketplace.ListingCard{
		{Publisher: "pub", Slug: "mp-shop", Name: "Shop", LatestVersion: ver},
		{Publisher: "other-pub", Slug: "mp-shop", Name: "Shop clone", LatestVersion: ver},
	}
	var list struct {
		Listings []marketplace.ListingCard `json:"listings"`
	}
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list.Listings) != 2 {
		t.Fatalf("listings: %d want 2", len(list.Listings))
	}
	for _, c := range list.Listings {
		switch c.Publisher {
		case "pub":
			if !c.Installed || c.UpdateAvailable {
				t.Fatalf("pub card: %+v want installed, no update", c)
			}
		case "other-pub":
			if c.Installed || c.UpdateAvailable {
				t.Fatalf("other-pub card: %+v want no install flags", c)
			}
		default:
			t.Fatalf("unexpected publisher %q", c.Publisher)
		}
	}
}

func TestMarketplaceListBundleInstallFlags(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "mp-shop", "workspace": "ws-a",
	}, nil); st != 200 && st != 201 {
		t.Fatalf("install: %d", st)
	}
	f.listings = []marketplace.ListingCard{{
		Publisher: "pub", Slug: "starter", Name: "Starter", Kind: "bundle", LatestVersion: "1.0.0",
		Apps: []marketplace.BundleMember{{Publisher: "pub", Slug: "mp-shop", Version: "2.0.0"}},
	}}
	var list struct {
		Listings []marketplace.ListingCard `json:"listings"`
	}
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list.Listings) != 1 {
		t.Fatalf("listings: %d want 1", len(list.Listings))
	}
	c := list.Listings[0]
	if !c.Installed || !c.UpdateAvailable || c.UpdateCount != 1 {
		t.Fatalf("bundle with outdated member: %+v want installed, update_available, update_count=1", c)
	}

	f.listings = []marketplace.ListingCard{{
		Publisher: "pub", Slug: "empty-suite", Name: "Empty", Kind: "bundle", LatestVersion: "1.0.0",
		Apps: []marketplace.BundleMember{{Publisher: "pub", Slug: "mp-nope", Version: "1.0.0"}},
	}}
	list.Listings = nil // omitempty flags are absent from JSON; decoding into reused elements would keep stale values
	if st := admin.do("GET", "/api/v1/org/marketplace/listings", nil, &list); st != 200 {
		t.Fatalf("list empty bundle: %d", st)
	}
	c = list.Listings[0]
	if c.Installed || c.UpdateAvailable || c.UpdateCount != 0 {
		t.Fatalf("bundle no installs: %+v want no flags", c)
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
