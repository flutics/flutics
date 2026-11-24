package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestPublicShellConfigAnonymous(t *testing.T) {
	e := setup(t)
	var out map[string]any
	if st := e.anon().do("GET", "/api/v1/public/shell-config", nil, &out); st != 200 {
		t.Fatalf("shell-config: %d", st)
	}
	if out["content_url"] != e.svc.Cfg.ContentURL {
		t.Fatalf("content_url: %v want %s", out["content_url"], e.svc.Cfg.ContentURL)
	}
	if out["shell_url"] != e.svc.Cfg.PublicURL {
		t.Fatalf("shell_url: %v want %s", out["shell_url"], e.svc.Cfg.PublicURL)
	}
}

func TestContentOriginPublicRedirect(t *testing.T) {
	e := setup(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/p/acme-sales/"+linkfixtureSlug+"/t/demo-token", nil)
	New(e.svc).ContentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("redirect status: %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, e.srv.URL) || !strings.Contains(loc, "/p/acme-sales/"+linkfixtureSlug+"/t/demo-token") {
		t.Fatalf("location: %s", loc)
	}
}

func TestPublicAppHostPageAndToken(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, fixturePublicFormYAML), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)

	resp, err := http.Get(e.content.URL + "/w/ws-a/apps/fixture-public-form/")
	must(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	html := string(body)
	if resp.StatusCode != 200 {
		t.Fatalf("host status: %d", resp.StatusCode)
	}
	if !strings.Contains(html, "host.css") || !strings.Contains(html, "importmap") {
		t.Fatalf("host page missing toolchain css or import map: %s", html)
	}
	if !strings.Contains(html, "/tc/2026.10/host.css") {
		t.Fatalf("host page missing host.css: %s", html)
	}
	if !strings.Contains(html, `"@meadow/sdk"`) {
		t.Fatalf("host page missing sdk import map: %s", html)
	}
	if !strings.Contains(html, `"api"`) || !strings.Contains(html, "/api/v1/w/ws-a/apps/fixture-public-form") {
		t.Fatalf("host page missing runtime api in meadow-config: %s", html)
	}

	var tok map[string]any
	if st := e.anon().do("POST", "/api/v1/public/w/ws-a/apps/fixture-public-form/token", nil, &tok); st != 200 {
		t.Fatalf("public token: %d", st)
	}
	if tok["token"] == nil || tok["api_url"] == nil || !strings.Contains(tok["api_url"].(string), "/api/v1/w/ws-a/apps/fixture-public-form") {
		t.Fatalf("token payload: %v", tok)
	}
}
