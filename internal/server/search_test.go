package server

import (
	"context"
	"testing"
)

func TestWorkspaceLinksAndSearch(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	viewer, outsider := e.login("viewer"), e.login("outsider")
	var appID, schema string
	must(t, e.svc.DB.QueryRow(ctx, `select id, schema_name from flutics.apps where slug = 'fixture-crm'`).Scan(&appID, &schema))
	for _, name := range []string{"Acme Corp", "Beta Acme Ltd", "Zed"} {
		_, err := e.svc.DB.Exec(ctx, `insert into `+schema+`.companies(name) values ($1)`, name)
		must(t, err)
	}

	var links struct {
		Links map[string]map[string]string `json:"links"`
	}
	if st := viewer.do("GET", "/api/v1/w/ws-a/links", nil, &links); st != 200 || links.Links["fixture-crm"]["company"] != "/companies/{id}" {
		t.Fatalf("links: %d %+v", st, links)
	}

	var out struct {
		Results []struct{ App, Type, ID, Title, Path string }
		Errors  map[string]string
	}
	if st := viewer.do("POST", "/api/v1/w/ws-a/search", map[string]any{"q": "acme"}, &out); st != 200 || len(out.Results) != 2 || len(out.Errors) != 0 {
		t.Fatalf("search: %d %+v", st, out)
	}
	if r := out.Results[0]; r.Title != "Acme Corp" || r.App != "fixture-crm" || r.Type != "company" || r.Path != "/companies/"+r.ID {
		t.Fatalf("ranking or link: %+v", out.Results)
	}

	// An app token of another user works the same; the token's workspace must match.
	tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(e.users["member"].ID, appID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	app := e.anon()
	app.bearer, app.origin = tok, ""
	if st := app.do("POST", "/api/v1/w/ws-a/search", map[string]any{"q": "zed"}, &out); st != 200 || len(out.Results) != 1 {
		t.Fatalf("app token search: %d %+v", st, out)
	}
	if st := app.do("POST", "/api/v1/w/ws-b/search", map[string]any{"q": "zed"}, nil); st != 404 {
		t.Fatalf("app token on another workspace: %d", st)
	}

	// Anonymous callers and users outside the workspace are refused.
	for name, c := range map[string]*client{"anon": e.anon(), "outsider": outsider} {
		if st := c.do("POST", "/api/v1/w/ws-a/search", map[string]any{"q": "acme"}, nil); st != 401 && st != 403 && st != 404 {
			t.Fatalf("%s search: %d", name, st)
		}
		if st := c.do("GET", "/api/v1/w/ws-a/links", nil, nil); st != 401 && st != 403 && st != 404 {
			t.Fatalf("%s links: %d", name, st)
		}
	}
}
