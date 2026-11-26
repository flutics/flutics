package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRouteTemplateFromStatusWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec, status: 200, routeTmpl: "POST /api/v1/w/{ws}/apps/publish"}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/w/default/apps/publish", nil)
	if got := routeTemplate(r, sw); got != "POST /api/v1/w/{ws}/apps/publish" {
		t.Fatalf("route=%q", got)
	}
}

func TestRouteTemplateUnmatchedWithoutWriterHint(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/w/default/apps/publish", nil)
	if got := routeTemplate(r, nil); got != "unmatched" {
		t.Fatalf("route=%q", got)
	}
}
