package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

func TestOrgHostSlug(t *testing.T) {
	s, ok := orgHostSlug("acme.cells.example.com", "cells.example.com")
	if !ok || s != "acme" {
		t.Fatalf("got %q %v", s, ok)
	}
	if _, ok := orgHostSlug("cells.example.com", "cells.example.com"); ok {
		t.Fatal("bare base should fail")
	}
	s, ok = orgHostSlug("www.cells.example.com", "cells.example.com")
	if !ok || s != "www" {
		t.Fatalf("single label www got %q %v", s, ok)
	}
}

func TestContentHostAppOrg(t *testing.T) {
	org, ws, ok := contentHostAppOrg("main.acme.content.example.com", "content.example.com")
	if !ok || org != "acme" || ws != "main" {
		t.Fatalf("got org=%q ws=%q ok=%v", org, ws, ok)
	}
}

func TestWantsHTMLResponse(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	if !wantsHTMLResponse(req) {
		t.Fatal("GET / with text/html")
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	req.Header.Set("Accept", "text/html")
	if wantsHTMLResponse(req) {
		t.Fatal("api path")
	}
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Accept", "text/html")
	if wantsHTMLResponse(req) {
		t.Fatal("mcp path")
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "application/json")
	if wantsHTMLResponse(req) {
		t.Fatal("json accept")
	}
}

func TestCellRequestOrigin(t *testing.T) {
	cfg := config.Config{
		Cell: config.Cell{Mode: true, BaseDomain: "cells.test"},
	}
	slug, _ := org.ParseSlug("acme")
	ro := &core.RequestOrg{Org: org.Org{Slug: slug}}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "acme.cells.test"
	req = req.WithContext(core.WithRequestOrg(req.Context(), ro))
	orig, ok := cellRequestOrigin(req, cfg)
	if !ok || orig != "https://acme.cells.test" {
		t.Fatalf("got %q %v", orig, ok)
	}
	req.Host = "beta.cells.test"
	if _, ok := cellRequestOrigin(req, cfg); ok {
		t.Fatal("host slug mismatch")
	}
	cfg.InsecureCookies = true
	req.Host = "acme.cells.test:18080"
	orig, ok = cellRequestOrigin(req, cfg)
	if !ok || orig != "http://acme.cells.test:18080" {
		t.Fatalf("insecure: got %q %v", orig, ok)
	}
}
