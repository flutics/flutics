package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/storage"
)

// Regression: on a cell, a published app must open from the org's own content host.
// It used to get one cell-wide content URL whose host the content listener rejected.
func TestCellPublishedAppOpensOnContentHost(t *testing.T) {
	e := setup(t)
	sys := org.WithSystem(t.Context())
	var old string
	must(t, e.svc.DB.QueryRow(sys, `select slug from flutics.orgs where id = $1`, e.org).Scan(&old))
	rename := `update flutics.orgs set slug = $2 where id = $1`
	_, err := e.svc.DB.Exec(sys, rename, e.org, "acme")
	must(t, err)
	t.Cleanup(func() { _, _ = e.svc.DB.Exec(org.WithSystem(t.Context()), rename, e.org, old) })

	e.svc.Cfg.Cell = config.Cell{Mode: true, BaseDomain: "cell.test", ContentBaseDomain: "usercontent.test"}
	e.svc.Store = &storage.Postgres{DB: e.svc.DB} // cell default; publish writes bundles to blobs
	var bundleKey string
	must(t, e.svc.DB.QueryRow(ctx, `select v.bundle_key from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		where a.slug = 'fixture-crm' and a.workspace_id = $1`, e.wsA.ID).Scan(&bundleKey))
	// setup() published fixture-crm with local storage; mirror bytes into postgres for this cell case.
	local := &storage.Local{Dir: filepath.Join(e.svc.Cfg.DataDir, "bundles")}
	b, err := local.Get(ctx, bundleKey)
	must(t, err)
	must(t, e.svc.Store.Put(ctx, bundleKey, b, "text/javascript"))
	s := New(e.svc)
	shell, content := s.Handler(), s.ContentHandler()
	const shellOrigin, contentOrigin = "http://acme.cell.test", "http://acme.usercontent.test"

	do := func(h http.Handler, method, url, origin string) (*httptest.ResponseRecorder, string) {
		req := httptest.NewRequest(method, url, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		b, _ := io.ReadAll(rr.Body)
		return rr, string(b)
	}
	check := func(got, want, what string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Fatalf("%s: %q does not contain %q", what, got, want)
		}
	}

	rr, body := do(shell, "GET", shellOrigin+"/api/v1/public/shell-config", "")
	check(body, `"content_url":"`+contentOrigin+`"`, "shell config")
	check(rr.Header().Get("Content-Security-Policy"), "frame-src "+contentOrigin+";", "shell CSP")

	rr, body = do(content, "GET", contentOrigin+"/w/ws-a/apps/fixture-crm/", "")
	if rr.Code != 200 {
		t.Fatalf("app document: %d %s", rr.Code, body)
	}
	check(rr.Header().Get("Content-Security-Policy"), "frame-ancestors "+shellOrigin+";", "content CSP")
	check(body, `"shell":"`+shellOrigin+`"`, "host config")
	check(body, `"api":"`+shellOrigin+`/api/v1/w/ws-a/apps/fixture-crm`, "host config")
	_, rest, _ := strings.Cut(body, `"bundle":"`)
	bundle, _, _ := strings.Cut(rest, `"`)
	if rr, body := do(content, "GET", contentOrigin+bundle, ""); rr.Code != 200 {
		t.Fatalf("app.js: %d %s", rr.Code, body)
	}
	if rr, _ := do(content, "GET", shellOrigin+"/w/ws-a/apps/fixture-crm/", ""); rr.Code != 404 {
		t.Fatalf("content on shell host: %d", rr.Code)
	}

	api := shellOrigin + scopedAppAPI("ws-a", "fixture-crm", "/queries/x")
	if rr, _ := do(shell, "OPTIONS", api, contentOrigin); rr.Code != 204 {
		t.Fatalf("preflight from own content origin: %d", rr.Code)
	}
	if rr, _ := do(shell, "OPTIONS", api, "http://other.usercontent.test"); rr.Code != 403 {
		t.Fatalf("preflight from another org's content origin: %d", rr.Code)
	}
}
