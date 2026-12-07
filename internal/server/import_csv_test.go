package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestImportCSVOverHTTP(t *testing.T) {
	e := setup(t)
	viewer, member, anon := e.login("viewer"), e.login("member"), e.anon()
	base := "/api/v1/w/ws-a/apps/fixture-crm/tables/companies/import"
	csv := "Name,domain,segment\nAcme,acme.test,smb\nBad,bad.test,nope\nGlobex,globex.test,enterprise\n"
	post := func(c *client, query string) (int, string) {
		resp := c.req("POST", base+query, strings.NewReader(csv), "text/csv")
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	mapping := "?mapping=" + url.QueryEscape(`{"Name":"name"}`) + ""

	if st, _ := post(anon, mapping); st != 401 {
		t.Fatalf("anonymous: want 401, got %d", st)
	}
	if st, _ := post(viewer, mapping); st != 403 { // viewers lack apps:execute
		t.Fatalf("viewer: want 403, got %d", st)
	}
	if st, body := post(member, mapping+"&agent=true"); st != 403 || !strings.Contains(body, "not_exposed") {
		t.Fatalf("agent import without agent: all: %d %s", st, body)
	}
	if st, body := post(member, mapping+"&dry_run=true"); st != 200 || !strings.Contains(body, `"written":2`) || !strings.Contains(body, `"failed":1`) {
		t.Fatalf("dry run: %d %s", st, body)
	}
	var list struct {
		RowCount int `json:"row_count"`
	}
	member.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/queries/list_companies", map[string]any{}, &list)
	if list.RowCount != 0 {
		t.Fatalf("dry run wrote %d rows", list.RowCount)
	}
	if st, body := post(member, mapping); st != 200 || !strings.Contains(body, `"written":2`) {
		t.Fatalf("import: %d %s", st, body)
	}
	member.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/queries/list_companies", map[string]any{}, &list)
	if list.RowCount != 2 {
		t.Fatalf("want 2 rows, got %d", list.RowCount)
	}
}

func TestExportCSVOverHTTP(t *testing.T) {
	e := setup(t)
	viewer, member, anon := e.login("viewer"), e.login("member"), e.anon()
	base := "/api/v1/w/ws-a/apps/fixture-crm/tables/companies"
	csv := "name,domain,segment\nAcme,acme.test,smb\nGlobex,globex.test,enterprise\n"
	if resp := member.req("POST", base+"/import", strings.NewReader(csv), "text/csv"); resp.StatusCode != 200 {
		t.Fatalf("seed import: %d", resp.StatusCode)
	}
	get := func(c *client, query string) (int, string, http.Header) {
		resp := c.req("GET", base+"/export.csv"+query, nil, "")
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	if st, _, _ := get(anon, ""); st != 401 {
		t.Fatalf("anonymous: want 401, got %d", st)
	}
	st, body, h := get(viewer, "?columns=name,segment&f.segment=enterprise") // read-only roles may export
	if st != 200 || body != "name,segment\nGlobex,enterprise\n" {
		t.Fatalf("filtered view: %d %q", st, body)
	}
	if !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.Contains(h.Get("Content-Disposition"), "companies.csv") {
		t.Fatalf("headers: %v", h)
	}
	if st, _, _ := get(viewer, "?columns=nope"); st != 400 {
		t.Fatalf("unknown column: %d", st)
	}
	if st, _, _ := get(viewer, "?limit=0"); st != 400 {
		t.Fatalf("bad limit: %d", st)
	}
}
