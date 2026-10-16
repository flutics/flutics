package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/allanbr/meadow/internal/core"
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
}

func TestPublicAppHostPageAndToken(t *testing.T) {
	e := setup(t)
	publishWaitlist(t, e, waitlistYAML)
	app, _ := e.svc.FindApp(ctx, "waitlist")
	_, err := e.svc.SetAppAudience(ctx, e.wsA.ID, app.ID, e.users["admin"].ID, mustManifest(t, waitlistYAML), core.SetAppAudienceInput{
		Mode: core.AudiencePublic, PublicEnabled: true,
	})
	must(t, err)

	resp, err := http.Get(e.content.URL + "/apps/waitlist/")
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
	if !strings.Contains(html, `"api"`) || !strings.Contains(html, "/api/v1/rt/apps/") {
		t.Fatalf("host page missing runtime api in meadow-config: %s", html)
	}

	var tok map[string]any
	if st := e.anon().do("POST", "/api/v1/public/workspaces/ws-a/apps/waitlist/token", nil, &tok); st != 200 {
		t.Fatalf("public token: %d", st)
	}
	if tok["token"] == nil || tok["api_url"] == nil || !strings.Contains(tok["api_url"].(string), "/api/v1/rt/apps/") {
		t.Fatalf("token payload: %v", tok)
	}
}
