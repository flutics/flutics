package core

import (
	"strings"
	"testing"
)

func TestEmailBrandingLogoURL(t *testing.T) {
	u := emailBrandingLogoURL("https://flutics.test", InstanceBranding{LogoKey: "branding/instance/logo"})
	if u != "https://flutics.test/api/v1/public/branding/logo" {
		t.Fatalf("got %q", u)
	}
	if emailBrandingLogoURL("https://flutics.test", InstanceBranding{LogoURL: "https://cdn/logo.png"}) != "https://cdn/logo.png" {
		t.Fatal("external logo url should win")
	}
	_, html := wrapEmailBranding("https://flutics.test", InstanceBranding{LogoKey: "branding/instance/logo"}, "hi", "<p>body</p>")
	if html == "" || !strings.Contains(html, "https://flutics.test/api/v1/public/branding/logo") || !strings.Contains(html, "body") {
		t.Fatalf("html: %q", html)
	}
}

func TestInstanceCompanyNameRuneLimit(t *testing.T) {
	name := strings.Repeat("é", 81)
	err := validateInstanceBranding(InstanceBranding{CompanyName: name})
	if err == nil {
		t.Fatal("expected company_name length error")
	}
}
