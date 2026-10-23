package config

import "testing"

func TestUpdateCheckOffByEnvironment(t *testing.T) {
	for _, tc := range []struct{ k, v, by string }{
		{"MEADOW_UPDATE_CHECK", "off", "MEADOW_UPDATE_CHECK"},
		{"DO_NOT_TRACK", "1", "DO_NOT_TRACK"},
	} {
		t.Run(tc.k, func(t *testing.T) {
			t.Setenv("MEADOW_UPDATE_CHECK", "")
			t.Setenv("DO_NOT_TRACK", "")
			t.Setenv(tc.k, tc.v)
			cfg := Load()
			if cfg.UpdateCheck || cfg.UpdateCheckOffBy != tc.by {
				t.Fatalf("check=%v by=%q", cfg.UpdateCheck, cfg.UpdateCheckOffBy)
			}
		})
	}
}
