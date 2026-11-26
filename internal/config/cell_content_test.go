package config

import "testing"

func TestLoadCellContentBaseDomain(t *testing.T) {
	t.Setenv("FLUTICS_CELL_MODE", "true")
	t.Setenv("FLUTICS_CELL_BASE_DOMAIN", "example.com")
	for domain, ok := range map[string]bool{
		"": true, "example-content.net": true, "example.com": false,
		"apps.example.com": false, "https://example-content.net": false,
	} {
		t.Setenv("FLUTICS_CONTENT_BASE_DOMAIN", domain)
		if _, err := LoadCell(); (err == nil) != ok {
			t.Errorf("%q: err=%v, want ok=%v", domain, err, ok)
		}
	}
}
