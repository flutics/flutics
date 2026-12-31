package core

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if d.SQL != "reset flutics.org_id" { // AfterRelease runs it in the background, so it may miss the count
		c.n.Add(1)
	}
	return ctx
}
func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// ListApps must issue a constant number of queries however many apps there are,
// and return what the per-app lookups return.
func TestListAppsQueryCountConstant(t *testing.T) {
	f := setup(t)
	_, err := f.publish(t, f.wsA, f.owner, crmApp)
	must(t, err)
	crm, err := f.s.FindAppInWorkspace(ctx, WorkspaceID(f.wsA.ID), "crm")
	must(t, err)
	fo, err := f.s.CreateFolder(ctx, f.wsA.ID, nil, "Sales", f.owner.ID)
	must(t, err)
	sub, err := f.s.CreateFolder(ctx, f.wsA.ID, &fo.ID, "EMEA", f.owner.ID)
	must(t, err)
	must(t, f.s.SetAppFolder(ctx, f.wsA.ID, crm.ID, &sub.ID))

	cfg := f.s.DB.Config()
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
	cp, err := pgxpool.NewWithConfig(ctx, cfg)
	must(t, err)
	defer cp.Close()
	counted := New(cp, f.s.Store, f.s.Cfg)

	count := func() (int64, []*AppInfo) {
		counter.n.Store(0)
		apps, err := counted.ListApps(ctx, f.wsA.ID)
		must(t, err)
		return counter.n.Load(), apps
	}
	add := func(n int) {
		for i := 0; i < n; i++ {
			slug := fmt.Sprintf("imp%d", len(mustApps(t, f))+i)
			r, err := f.publish(t, f.wsA, f.builder, importer(slug, []string{"crm.deals_v1", "crm.companies"}, "select count(*) as n from deals_v1"))
			must(t, err)
			must(t, f.s.SetAppFolder(ctx, f.wsA.ID, r.App.ID, &sub.ID))
		}
	}
	add(1)
	few, _ := count()
	add(4)
	many, apps := count()
	if few != many {
		t.Fatalf("ListApps queries grew with app count: 2 apps -> %d queries, %d apps -> %d", few, len(apps), many)
	}

	// Parity with the single-app path.
	for _, a := range apps {
		one, err := f.s.GetApp(ctx, WorkspaceID(f.wsA.ID), AppSlug(a.Slug))
		must(t, err)
		for _, x := range []struct {
			name      string
			got, want any
		}{
			{"imports", a.Imports, one.Imports}, {"exports", a.Exports, one.Exports},
			{"folder_path", a.FolderPath, one.FolderPath}, {"url", a.URL, one.URL},
			{"content_url", a.ContentURL, one.ContentURL}, {"public_url", a.PublicLink, one.PublicLink},
		} {
			if !reflect.DeepEqual(x.got, x.want) {
				t.Errorf("%s %s: list %+v, single %+v", a.Slug, x.name, x.got, x.want)
			}
		}
	}
	if got := find(apps[0].Imports, "crm.deals_v1"); apps[0].Slug != "crm" && got.Status == "" {
		t.Fatalf("importer import status empty: %+v", apps[0].Imports)
	}
	var crmInfo *AppInfo
	for _, a := range apps {
		if a.Slug == "crm" {
			crmInfo = a
		}
	}
	if crmInfo == nil || crmInfo.FolderPath != "Sales/EMEA" {
		t.Fatalf("crm folder path: %+v", crmInfo)
	}
}

func mustApps(t *testing.T, f *fixture) []*AppInfo {
	apps, err := f.s.ListApps(ctx, f.wsA.ID)
	must(t, err)
	return apps
}
