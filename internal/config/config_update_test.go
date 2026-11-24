package config

import "testing"

func TestUpdateCheckDisabledWithoutImage(t *testing.T) {
	t.Setenv("FLUTICS_UPDATE_IMAGE", "")
	t.Setenv("FLUTICS_UPDATE_CHECK", "")
	t.Setenv("DO_NOT_TRACK", "")
	cfg := Load()
	if cfg.UpdateCheck || cfg.UpdateCheckOffBy != "FLUTICS_UPDATE_IMAGE" || cfg.UpdateImage != "" {
		t.Fatalf("check=%v by=%q image=%q", cfg.UpdateCheck, cfg.UpdateCheckOffBy, cfg.UpdateImage)
	}
}

func TestUpdateCheckOffByEnvironment(t *testing.T) {
	for _, tc := range []struct{ k, v, by string }{
		{"FLUTICS_UPDATE_CHECK", "off", "FLUTICS_UPDATE_CHECK"},
		{"DO_NOT_TRACK", "1", "DO_NOT_TRACK"},
	} {
		t.Run(tc.k, func(t *testing.T) {
			t.Setenv("FLUTICS_UPDATE_CHECK", "")
			t.Setenv("DO_NOT_TRACK", "")
			t.Setenv("FLUTICS_UPDATE_IMAGE", "example/flutics")
			t.Setenv(tc.k, tc.v)
			cfg := Load()
			if cfg.UpdateCheck || cfg.UpdateCheckOffBy != tc.by {
				t.Fatalf("check=%v by=%q", cfg.UpdateCheck, cfg.UpdateCheckOffBy)
			}
		})
	}
}
