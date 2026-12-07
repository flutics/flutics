package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDocumentsHTTP(t *testing.T) {
	e := setup(t)
	owner, builder, viewer, outsider := e.login("owner"), e.login("builder"), e.login("viewer"), e.login("outsider")
	base := "/api/v1/w/ws-a/apps/fixture-crm/documents"
	set := map[string]any{"template": "<h1>{{brand.name}}</h1><table><tr data-each><td>{{name}}</td></tr></table>", "query": "list_companies"}

	// Setting needs update permission and ownership/admin; reading roles may not.
	for name, c := range map[string]*client{"viewer": viewer, "builder (not creator)": builder, "outsider": outsider} {
		if st := c.do("PUT", base+"/companies", set, nil); st != 403 && st != 404 {
			t.Fatalf("%s set: %d", name, st)
		}
	}
	if st := owner.do("PUT", base+"/Bad-ID", set, nil); st != 400 {
		t.Fatalf("bad id: %d", st)
	}
	if st := owner.do("PUT", base+"/companies", map[string]any{"template": "<p>x</p>", "query": "nope"}, nil); st != 400 {
		t.Fatalf("unknown query: %d", st)
	}
	if st := owner.do("PUT", base+"/companies", set, nil); st != 200 {
		t.Fatalf("set: %d", st)
	}

	var list struct {
		Documents []struct{ ID, Query, Filename string } `json:"documents"`
	}
	if st := viewer.do("GET", base, nil, &list); st != 200 || len(list.Documents) != 1 || list.Documents[0].ID != "companies" || list.Documents[0].Filename != "companies.pdf" {
		t.Fatalf("list: %d %+v", st, list)
	}
	if st := outsider.do("GET", base, nil, nil); st != 403 && st != 404 {
		t.Fatalf("outsider list: %d", st)
	}

	// A viewer renders; the signed URL serves a PDF.
	var out struct{ URL, Filename string }
	if st := viewer.do("POST", base+"/companies/render", map[string]any{}, &out); st != 200 || out.Filename != "companies.pdf" {
		t.Fatalf("render: %d %+v", st, out)
	}
	res, err := http.Get(out.URL)
	must(t, err)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(string(body), "%PDF-") {
		t.Fatalf("download: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}

	// Unknown document, a user without access, and anonymous callers are refused.
	if st := viewer.do("POST", base+"/missing/render", map[string]any{}, nil); st != 404 {
		t.Fatalf("missing: %d", st)
	}
	if st := outsider.do("POST", base+"/companies/render", map[string]any{}, nil); st != 403 && st != 404 {
		t.Fatalf("outsider render: %d", st)
	}
	if st := e.anon().do("POST", base+"/companies/render", map[string]any{}, nil); st != 401 {
		t.Fatalf("anon render: %d", st)
	}
}
