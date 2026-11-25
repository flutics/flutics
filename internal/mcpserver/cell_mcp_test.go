package mcpserver_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/client"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/scaffold"
	"github.com/flutics/flutics/internal/server"
	"github.com/flutics/flutics/internal/testdb"
)

// TestCellMCPPublishApplyOrgHostURLs checks publish/apply API responses (what MCP tools return
// over /mcp loopback) use each org's public shell origin, not the content domain.
func TestCellMCPPublishApplyOrgHostURLs(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "mcp_cell_urls")
	cfg.DisableRateLimit = true
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "flutics.com"
	cfg.InsecureCookies = true
	cfg.ContentURL = "https://usercontent.example"
	cfg.MCPEnabled = true
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	srvAddr := srv.Listener.Addr().String()
	cfg.PublicURL = "https://cell-internal.example"
	svc := core.New(pool, st, cfg)
	svc.Limiter.Disabled = true
	mux.Handle("/", server.New(svc).Handler())

	sys := org.WithSystem(context.Background())
	must(t, svc.EnsureBuiltinsAllOrgs(sys))

	oc := struct {
		slug, email, appSlug, wantOrigin string
		id                               org.ID
	}{
		"default", "a@example.com", "cell-mcp-default", "http://default.flutics.com", org.DefaultID,
	}
	{
		tenant := org.WithContext(context.Background(), oc.id)
		u, err := svc.CreateUser(tenant, oc.id.String(), oc.email, "Dev", "correct-horse-1", "local", nil)
		must(t, err)
		must(t, svc.EnsureDefaultWorkspace(tenant, oc.id, u.ID))
		ws, err := svc.GetWorkspace(tenant, "default")
		must(t, err)
		must(t, svc.AddMember(tenant, ws.ID, u.ID, "local"))
		must(t, svc.SetSubjectRoles(tenant, ws.ID, "user", u.ID, []string{svc.BuiltinRoleID(tenant, "Admin")}))
		tok, _, err := svc.CreateAPIToken(tenant, u.ID, ws.ID, "mcp-"+oc.slug, []string{"*"}, 0)
		must(t, err)

		host := oc.slug + ".flutics.com"
		api := &client.Client{URL: srv.URL, Token: tok, HTTP: &http.Client{Transport: roundTripHost{host: host, addr: srvAddr}}}

		files, err := scaffold.Files(oc.appSlug, "Cell MCP App")
		must(t, err)
		man := []byte(files["flutics.yaml"] + "\nagent: all\n")
		src := map[string]string{}
		for p, c := range files {
			if strings.HasPrefix(p, "src/") {
				src[p] = c
			}
		}
		bundle, err := bundler.BuildFiles(src, true)
		must(t, err)

		pub, err := api.PublishBytes("default", man, bundle, client.PublishOptions{Trigger: "mcp-cell-test"})
		must(t, err)
		wantURL := oc.wantOrigin + "/w/default/apps/" + oc.appSlug
		app, _ := pub["app"].(map[string]any)
		got, _ := app["url"].(string)
		if got != wantURL {
			t.Fatalf("%s publish url: %v want %q", oc.slug, got, wantURL)
		}
		if strings.Contains(got, "usercontent") {
			t.Fatalf("publish url must not use content origin: %v", got)
		}

		list, err := api.AppsSearch("default", "")
		must(t, err)
		found := false
		for _, a := range list {
			if a["slug"] == oc.appSlug && a["url"] == wantURL {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s list missing url %q: %+v", oc.slug, wantURL, list)
		}

		detail, err := api.App("default", oc.appSlug)
		must(t, err)
		if detail["url"] != wantURL {
			t.Fatalf("%s get_app url: %v", oc.slug, detail["url"])
		}
		if strings.Contains(detail["url"].(string), "usercontent") {
			t.Fatalf("%s url leaked content host: %v", oc.slug, detail["url"])
		}

		applyYAML := "apiVersion: flutics/v1\nworkspace: default\nsettings:\n  sharing_enabled: true\n"
		applyRes, err := api.ApplyConfig("default", applyYAML, true, false)
		must(t, err)
		if applyRes["dry_run"] != true {
			t.Fatalf("%s apply dry_run: %+v", oc.slug, applyRes)
		}
	}
}

type roundTripHost struct {
	host, addr string
}

func (r roundTripHost) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Host = r.host
	req.Header.Del("Origin")
	base := http.DefaultTransport
	if tr, ok := base.(*http.Transport); ok && r.addr != "" {
		cp := tr.Clone()
		cp.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", r.addr)
		}
		base = cp
	}
	return base.RoundTrip(req)
}
