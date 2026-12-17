package server

import (
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

var mpShopV110 = []byte(`manifest: 1
name: Shop
slug: mp-shop
version: 1.1.0
toolchain: "2026.10"
tables:
  items:
    columns:
      name: { type: text }
      note: { type: text }
`)

var mpShopV200Destructive = []byte(`manifest: 1
name: Shop
slug: mp-shop
version: 2.0.0
toolchain: "2026.10"
tables:
  items:
    columns:
      sku: { type: text }
`)

func execMust(t *testing.T, e *env, sql string, args ...any) {
	t.Helper()
	_, err := e.svc.DB.Exec(ctx, sql, args...)
	must(t, err)
}

func mpInstall(t *testing.T, e *env) {
	t.Helper()
	admin := e.login("admin")
	var res map[string]any
	if st := admin.do("POST", "/api/v1/org/marketplace/install", map[string]any{
		"publisher": "pub", "slug": "shop", "workspace": "ws-a",
	}, &res); st != 201 && st != 200 {
		t.Fatalf("install: %d %+v", st, res)
	}
}

func TestMarketplaceAutoUpdateAPI(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	owner, admin, member := e.login("owner"), e.login("admin"), e.login("member")

	if st := member.do("GET", "/api/v1/admin/marketplace/auto-update", nil, nil); st != 403 {
		t.Fatalf("member admin GET: %d", st)
	}
	if st := member.do("PUT", "/api/v1/admin/marketplace/auto-update", map[string]any{"value": "on"}, nil); st != 403 {
		t.Fatalf("member admin PUT: %d", st)
	}
	var inst map[string]any
	if st := owner.do("PUT", "/api/v1/admin/marketplace/auto-update", map[string]any{"value": "on"}, &inst); st != 200 {
		t.Fatalf("owner admin PUT: %d", st)
	}
	if inst["effective"] != "on" {
		t.Fatalf("admin effective: %+v", inst)
	}
	if st := owner.do("PUT", "/api/v1/admin/marketplace/auto-update", map[string]any{"value": "maybe"}, nil); st != 400 {
		t.Fatalf("admin bad value: %d", st)
	}

	if st := member.do("PUT", "/api/v1/workspaces/ws-a/marketplace/auto-update", map[string]any{"value": "on"}, nil); st != 403 {
		t.Fatalf("member ws PUT: %d", st)
	}
	var ws map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/marketplace/auto-update", nil, &ws); st != 200 {
		t.Fatalf("ws GET: %d", st)
	}
	if ws["source"] != "global" || ws["effective"] != "on" {
		t.Fatalf("ws inherit from global: %+v", ws)
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/marketplace/auto-update", map[string]any{"value": "off"}, &ws); st != 200 {
		t.Fatalf("ws PUT: %d", st)
	}
	if ws["effective"] != "off" {
		t.Fatalf("ws off: %+v", ws)
	}

	mpInstall(t, e)
	var app map[string]any
	if st := admin.do("GET", "/api/v1/w/ws-a/apps/mp-shop/auto-update", nil, &app); st != 200 {
		t.Fatalf("app GET: %d", st)
	}
	if app["marketplace"] != true {
		t.Fatalf("marketplace flag: %+v", app)
	}
	if st := admin.do("PUT", "/api/v1/w/ws-a/apps/nope/auto-update", map[string]any{"value": "on"}, nil); st != 404 {
		t.Fatalf("unknown app: %d", st)
	}
	if st := member.do("PUT", "/api/v1/w/ws-a/apps/mp-shop/auto-update", map[string]any{"value": "on"}, nil); st != 403 {
		t.Fatalf("member app PUT: %d", st)
	}
	if st := admin.do("PUT", "/api/v1/w/ws-a/apps/mp-shop/auto-update", map[string]any{"value": "bad"}, nil); st != 400 {
		t.Fatalf("app bad value: %d", st)
	}
}

func TestMarketplaceInstallRecordsProvenance(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	var pub, listing, ver, by string
	must(t, e.svc.DB.QueryRow(ctx, `select coalesce(marketplace_publisher,''), coalesce(marketplace_listing,''),
		coalesce(marketplace_version,''), coalesce(marketplace_installed_by::text,'')
		from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where w.slug = 'ws-a' and a.slug = 'mp-shop'`).
		Scan(&pub, &listing, &ver, &by))
	if pub != "pub" || listing != "shop" || ver != "1.0.0" || by == "" {
		t.Fatalf("provenance: pub=%q listing=%q ver=%q by=%q", pub, listing, ver, by)
	}
}

func TestMarketplaceAutoUpdatePoller(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	adminID := e.users["admin"].ID
	execMust(t, e, `update flutics.orgs set marketplace_auto_update = 'on' where id = $1`, org.DefaultID.String())
	execMust(t, e, `update flutics.apps set marketplace_installed_by = $1 where slug = 'mp-shop'`, adminID)

	f.listingVersion = "1.1.0"
	f.manifestYAML = mpShopV110
	if err := e.server.MarketplaceAutoUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	var ver string
	must(t, e.svc.DB.QueryRow(ctx, `select marketplace_version from flutics.apps a join flutics.workspaces w on w.id = a.workspace_id where w.slug = 'ws-a' and a.slug = 'mp-shop'`).Scan(&ver))
	if ver != "1.1.0" {
		t.Fatalf("marketplace_version=%q want 1.1.0", ver)
	}
	var col bool
	must(t, e.svc.DB.QueryRow(ctx, `select exists(select 1 from information_schema.columns where table_schema like 'app_%' and table_name = 'items' and column_name = 'note')`).Scan(&col))
	if !col {
		t.Fatal("expected note column from 1.1.0 migration")
	}
}

func TestMarketplaceAutoUpdatePollerOff(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	execMust(t, e, `update flutics.apps set marketplace_installed_by = $1 where slug = 'mp-shop'`, e.users["admin"].ID)
	f.listingVersion = "1.1.0"
	f.manifestYAML = mpShopV110
	if err := e.server.MarketplaceAutoUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	var ver string
	must(t, e.svc.DB.QueryRow(ctx, `select coalesce(marketplace_version,'') from flutics.apps where slug = 'mp-shop'`).Scan(&ver))
	if ver != "1.0.0" {
		t.Fatalf("off: marketplace_version=%q want 1.0.0", ver)
	}
}

func TestMarketplaceAutoUpdateSkipsDestructive(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	execMust(t, e, `update flutics.orgs set marketplace_auto_update = 'on'`)
	execMust(t, e, `update flutics.apps set marketplace_installed_by = $1 where slug = 'mp-shop'`, e.users["admin"].ID)
	f.listingVersion = "2.0.0"
	f.manifestYAML = mpShopV200Destructive
	if err := e.server.MarketplaceAutoUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	var ver string
	must(t, e.svc.DB.QueryRow(ctx, `select marketplace_version from flutics.apps where slug = 'mp-shop'`).Scan(&ver))
	if ver != "1.0.0" {
		t.Fatalf("destructive skip: ver=%q want 1.0.0", ver)
	}
	var col bool
	must(t, e.svc.DB.QueryRow(ctx, `select exists(select 1 from information_schema.columns where table_schema like 'app_%' and table_name = 'items' and column_name = 'name')`).Scan(&col))
	if !col {
		t.Fatal("destructive skip must keep the name column")
	}
}

func TestMarketplaceAutoUpdateSkipsAfterNonMarketplacePublish(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	execMust(t, e, `update flutics.app_versions av set trigger = 'cli' from flutics.apps a where a.current_version_id = av.id and a.slug = 'mp-shop'`)
	execMust(t, e, `update flutics.orgs set marketplace_auto_update = 'on'`)
	execMust(t, e, `update flutics.apps set marketplace_installed_by = $1 where slug = 'mp-shop'`, e.users["admin"].ID)
	f.listingVersion = "1.1.0"
	f.manifestYAML = mpShopV110
	if err := e.server.MarketplaceAutoUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	var ver string
	must(t, e.svc.DB.QueryRow(ctx, `select marketplace_version from flutics.apps where slug = 'mp-shop'`).Scan(&ver))
	if ver == "1.1.0" {
		t.Fatal("poller must skip when current trigger is not marketplace")
	}
}

func TestMarketplaceAutoUpdateDeletedInstaller(t *testing.T) {
	e, f := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	execMust(t, e, `update flutics.orgs set marketplace_auto_update = 'on'`)
	execMust(t, e, `update flutics.apps set marketplace_installed_by = null where slug = 'mp-shop'`)
	f.listingVersion = "1.1.0"
	f.manifestYAML = mpShopV110
	if err := e.server.MarketplaceAutoUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	var ver string
	must(t, e.svc.DB.QueryRow(ctx, `select marketplace_version from flutics.apps where slug = 'mp-shop'`).Scan(&ver))
	if ver != "1.0.0" {
		t.Fatalf("no installer: ver=%q want 1.0.0", ver)
	}
}

// A publish (or delete) that lands while the poller is fetching must win.
func TestMarketplaceAutoUpdateStaleSnapshot(t *testing.T) {
	e, _ := marketplaceFakeEnv(t, true)
	mpInstall(t, e)
	var wsID string
	must(t, e.svc.DB.QueryRow(ctx, `select workspace_id from flutics.apps where slug = 'mp-shop'`).Scan(&wsID))
	_, err := e.svc.Publish(ctx, core.PublishInput{WorkspaceID: wsID, ManifestYAML: mpShopV110, Bundle: []byte("x"),
		ActorID: e.users["admin"].ID, Perms: rbac.Set{rbac.AppsUpdate: true}, ExpectVersionID: org.DefaultID.String()})
	if ae, ok := core.AsError(err); !ok || ae.Status != 409 {
		t.Fatalf("stale publish: %v want 409", err)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.app_versions av join flutics.apps a on a.id = av.app_id where a.slug = 'mp-shop'`).Scan(&n))
	if n != 1 {
		t.Fatalf("versions=%d want 1", n)
	}
}
