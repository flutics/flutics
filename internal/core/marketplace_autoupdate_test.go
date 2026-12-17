package core

import "testing"

func TestResolveMarketplaceAutoUpdate(t *testing.T) {
	tests := []struct {
		app, ws, global  string
		wantEff, wantSrc string
	}{
		{"on", "off", "off", "on", "app"},
		{"off", "on", "on", "off", "app"},
		{"inherit", "on", "off", "on", "workspace"},
		{"inherit", "off", "on", "off", "workspace"},
		{"inherit", "inherit", "on", "on", "global"},
		{"inherit", "inherit", "off", "off", "global"},
	}
	for _, tc := range tests {
		eff, src := ResolveMarketplaceAutoUpdate(tc.app, tc.ws, tc.global)
		if eff != tc.wantEff || src != tc.wantSrc {
			t.Fatalf("%+v: got %q/%q want %q/%q", tc, eff, src, tc.wantEff, tc.wantSrc)
		}
	}
}
