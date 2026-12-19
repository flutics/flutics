package server

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/url"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/marketplace"
	"github.com/flutics/flutics/internal/rbac"
)

type bundleFakeMarketplace struct {
	keys          *marketplace.KeySet
	priv          ed25519.PrivateKey
	kid           string
	badMemberSign bool
}

func (f *bundleFakeMarketplace) ListListings(ctx context.Context, q url.Values) (marketplace.ListingsResult, error) {
	return marketplace.ListingsResult{Listings: []marketplace.ListingCard{
		{Publisher: "pub", Slug: "suite", Name: "Suite", Kind: "bundle", LatestVersion: "1.0.0"},
	}}, nil
}

func (f *bundleFakeMarketplace) GetListing(ctx context.Context, publisher, slug string) (marketplace.ListingDetail, error) {
	if slug == "suite" {
		var d marketplace.ListingDetail
		d.Kind = "bundle"
		d.Slug = "suite"
		d.Name = "Suite"
		d.Versions = []marketplace.VersionMeta{{
			Version: "1.0.0",
			Kid:     f.kid,
			Apps: []marketplace.BundleMember{
				{Publisher: "pub", Slug: "mp-a", Version: "1.0.0"},
				{Publisher: "pub", Slug: "mp-b", Version: "1.0.0"},
			},
		}}
		return d, nil
	}
	var d marketplace.ListingDetail
	d.Slug = slug
	d.Name = slug
	d.Versions = []marketplace.VersionMeta{{Version: "1.0.0", Kid: f.kid}}
	return d, nil
}

var (
	mpMemberAManifest = []byte(`manifest: 1
name: A
slug: mp-a
version: 1.0.0
toolchain: "2026.10"
tables:
  items:
    columns:
      name: { type: text }
`)
	mpMemberBManifest = []byte(`manifest: 1
name: B
slug: mp-b
version: 1.0.0
toolchain: "2026.10"
tables:
  items:
    columns:
      name: { type: text }
`)
)

func (f *bundleFakeMarketplace) memberBundle(slug string, man []byte, badSig bool) marketplace.Bundle {
	bun := []byte(fmt.Sprintf("export default function %s(){}", slug))
	priv := f.priv
	if badSig {
		_, other, _ := ed25519.GenerateKey(nil)
		priv = other
	}
	sha, sig := marketplace.SignTestBundle(priv, f.kid, man, bun)
	return marketplace.Bundle{Manifest: man, Bundle: bun, SHA256: sha, Signature: sig, Kid: f.kid}
}

func (f *bundleFakeMarketplace) DownloadBundle(ctx context.Context, publisher, slug, version string) (marketplace.Bundle, error) {
	if slug == "suite" {
		man := []byte(`manifest: 1
kind: bundle
name: Suite
slug: suite
version: 1.0.0
apps:
  - pub/mp-a@1.0.0
  - pub/mp-b@1.0.0
`)
		sha, sig := marketplace.SignTestBundle(f.priv, f.kid, man, nil)
		return marketplace.Bundle{Manifest: man, Bundle: nil, SHA256: sha, Signature: sig, Kid: f.kid}, nil
	}
	if slug == "mp-a" {
		return f.memberBundle("mp-a", mpMemberAManifest, false), nil
	}
	if slug == "mp-b" {
		return f.memberBundle("mp-b", mpMemberBManifest, f.badMemberSign), nil
	}
	return marketplace.Bundle{}, fmt.Errorf("marketplace HTTP 404")
}

func (f *bundleFakeMarketplace) Keys() *marketplace.KeySet { return f.keys }

func bundleFakeEnv(t *testing.T, badMember bool) *env {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(nil)
	ks := marketplace.NewKeySet("http://127.0.0.1", nil)
	ks.SetKeysForTest(map[string]ed25519.PublicKey{"k1": priv.Public().(ed25519.PublicKey)})
	f := &bundleFakeMarketplace{keys: ks, priv: priv, kid: "k1", badMemberSign: badMember}
	e := setup(t)
	e.server.mpFake = f
	e.svc.Cfg.MarketplaceURL = "http://127.0.0.1"
	return e
}

func TestMarketplaceBundleDetailInstalled(t *testing.T) {
	e := bundleFakeEnv(t, false)
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, &res); st != 200 {
		t.Fatalf("install: %d %+v", st, res)
	}
	var detail map[string]any
	if st := admin.do("GET", "/api/v1/org/marketplace/listings/pub/suite", nil, &detail); st != 200 {
		t.Fatalf("detail: %d", st)
	}
	raw, ok := detail["bundle_installed"].([]any)
	if !ok || len(raw) != 1 {
		t.Fatalf("bundle_installed %+v", detail["bundle_installed"])
	}
	row, _ := raw[0].(map[string]any)
	if row["workspace"] != "ws-a" {
		t.Fatalf("workspace %+v", row)
	}
	apps, _ := row["apps"].([]any)
	if len(apps) != 2 {
		t.Fatalf("apps %+v", apps)
	}
}

func TestMarketplaceBundleInstallOrder(t *testing.T) {
	e := bundleFakeEnv(t, false)
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, &res); st != 200 {
		t.Fatalf("install: %d %+v", st, res)
	}
	if res["kind"] != "bundle" || res["ok"] != true {
		t.Fatalf("%+v", res)
	}
	for _, slug := range []string{"mp-a", "mp-b"} {
		var n int
		must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where w.slug = 'ws-a' and a.slug = $1`, slug).Scan(&n))
		if n != 1 {
			t.Fatalf("%s count=%d", slug, n)
		}
	}
}

func TestMarketplaceBundleSkipSameVersion(t *testing.T) {
	e := bundleFakeEnv(t, false)
	admin := e.login("admin")
	bf := e.server.mpFake.(*bundleFakeMarketplace)
	mb := bf.memberBundle("mp-a", mpMemberAManifest, false)
	perms, err := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Publish(ctx, core.PublishInput{WorkspaceID: e.wsA.ID, ManifestYAML: mb.Manifest, Bundle: mb.Bundle, ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, &res)
	if st != 200 {
		t.Fatalf("st=%d", st)
	}
	apps, _ := res["apps"].([]any)
	var skippedA bool
	for _, x := range apps {
		m, _ := x.(map[string]any)
		if m["slug"] == "mp-a" && m["status"] == "skipped" {
			skippedA = true
		}
	}
	if !skippedA {
		t.Fatalf("want mp-a skipped: %+v", res)
	}
}

func TestMarketplaceBundleInstallForbidden(t *testing.T) {
	e := bundleFakeEnv(t, false)
	member := e.login("member")
	if st := member.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, nil); st != 403 {
		t.Fatalf("member bundle install: %d want 403", st)
	}
}

func TestMarketplaceBundleStopOnMemberFailure(t *testing.T) {
	e := bundleFakeEnv(t, true)
	admin := e.login("admin")
	var res map[string]any
	st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, &res)
	if st != 200 || res["ok"] != false {
		t.Fatalf("st=%d %+v", st, res)
	}
	apps, _ := res["apps"].([]any)
	if len(apps) != 2 {
		t.Fatalf("apps %+v", apps)
	}
	m0 := apps[0].(map[string]any)
	m1 := apps[1].(map[string]any)
	if m0["status"] != "installed" || m1["status"] != "failed" {
		t.Fatalf("%+v %+v", m0, m1)
	}
}

// Reinstalling a bundle tracks a member installed before provenance was stored.
func TestMarketplaceBundleBackfillsSource(t *testing.T) {
	e := bundleFakeEnv(t, false)
	admin := e.login("admin")
	body := map[string]any{"publisher": "pub", "slug": "suite", "workspace": "ws-a"}
	if st := admin.do("POST", "/api/v1/org/marketplace/install", body, nil); st != 200 {
		t.Fatalf("st=%d", st)
	}
	_, err := e.svc.DB.Exec(ctx, `update flutics.apps set marketplace_publisher = null where slug = 'mp-a'`)
	must(t, err)
	if st := admin.do("POST", "/api/v1/org/marketplace/install", body, nil); st != 200 {
		t.Fatalf("reinstall st=%d", st)
	}
	var pub string
	must(t, e.svc.DB.QueryRow(ctx, `select coalesce(marketplace_publisher, '') from flutics.apps where slug = 'mp-a'`).Scan(&pub))
	if pub != "pub" {
		t.Fatalf("publisher=%q want pub", pub)
	}
}

func TestMarketplaceBundleDetailIgnoresUnmanagedSlugCollision(t *testing.T) {
	e := bundleFakeEnv(t, false)
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "suite", "workspace": "ws-a",
	}, nil); st != 200 {
		t.Fatalf("install: %d", st)
	}
	// mp-a was hand-republished (provenance kept, version no longer marketplace-triggered); mp-b stays managed.
	_, err := e.svc.DB.Exec(ctx, `update flutics.app_versions set trigger = 'manual'
		where id = (select current_version_id from flutics.apps where slug = 'mp-a')`)
	must(t, err)
	var detail struct {
		Installed []struct {
			Apps []struct{ Slug string } `json:"apps"`
		} `json:"bundle_installed"`
	}
	if st := admin.do("GET", "/api/v1/org/marketplace/listings/pub/suite", nil, &detail); st != 200 {
		t.Fatalf("detail: %d", st)
	}
	if len(detail.Installed) != 1 || len(detail.Installed[0].Apps) != 1 || detail.Installed[0].Apps[0].Slug != "mp-b" {
		t.Fatalf("bundle_installed %+v, want only mp-b", detail.Installed)
	}
}
