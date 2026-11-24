package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestScopedAppAPIAndContentOrigin(t *testing.T) {
	e := setup(t)
	c := e.login("member")
	var tok struct {
		Token string `json:"token"`
	}
	if st := c.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/token"), nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	var rows map[string]any
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{"args": map[string]any{"limit": 1}}, &rows); st != 200 {
		t.Fatalf("scoped rt query ws-a: %d", st)
	}
	if st := rt.do("POST", scopedAppAPI("ws-b", "fixture-crm", "/queries/list_deals"), map[string]any{}, nil); st != 404 {
		t.Fatalf("wrong workspace slug: want 404, got %d", st)
	}
	if st := rt.do("POST", "/api/v1/rt/apps/fixture-crm/queries/list_deals", map[string]any{}, nil); st != 404 {
		t.Fatalf("legacy unscoped rt path: want 404, got %d", st)
	}
	h := e.content.Config.Handler
	for _, path := range []string{"/apps/fixture-crm/", "/apps/crm/", "/w/other-ws/apps/fixture-crm/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("unscoped content %s: %d", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/w/ws-a/apps/fixture-crm/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("scoped content: %d", rec.Code)
	}
}
