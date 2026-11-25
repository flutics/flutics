package core

import "testing"

func TestIsOAuthCIMDClientID(t *testing.T) {
	if !isOAuthCIMDClientID("https://example.com/.well-known/oauth-client") {
		t.Fatal("https URL should be CIMD")
	}
	if isOAuthCIMDClientID("http://example.com/x") {
		t.Fatal("http rejected")
	}
	if isOAuthCIMDClientID("flt_dcr_abc") {
		t.Fatal("DCR id rejected")
	}
}
