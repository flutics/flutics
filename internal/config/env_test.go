package config

import (
	"bytes"
	"log/slog"
	"testing"
)

func TestLookupEnv(t *testing.T) {
	cases := []struct {
		name    string
		flutics string
		meadow  string
		want    string
		wantOk  bool
	}{
		{"only new", "new-val", "", "new-val", true},
		{"only old", "", "old-val", "old-val", true},
		{"both same", "same", "same", "same", true},
		{"both different", "wins", "loses", "wins", true},
		{"neither", "", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FLUTICS_TESTVAR", tc.flutics)
			t.Setenv("MEADOW_TESTVAR", tc.meadow)
			got, ok := LookupEnv("TESTVAR")
			if ok != tc.wantOk || got != tc.want {
				t.Fatalf("LookupEnv() = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOk)
			}
		})
	}
}

func TestLookupEnv_conflictWarns(t *testing.T) {
	var buf bytes.Buffer
	h := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	t.Setenv("FLUTICS_CONFLICT", "a")
	t.Setenv("MEADOW_CONFLICT", "b")
	LookupEnv("CONFLICT")
	LookupEnv("CONFLICT")
	if !bytes.Contains(buf.Bytes(), []byte("CONFLICT")) {
		t.Fatalf("expected conflict warning, got %q", buf.Bytes())
	}
}
