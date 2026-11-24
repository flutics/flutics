package server

import "testing"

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
