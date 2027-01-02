//go:build loadtest

package main

import (
	"testing"
)

func TestLoadtestPprofListenAddr(t *testing.T) {
	tests := []struct {
		env  string
		want string
	}{
		{"", ""},
		{"127.0.0.1:6060", "127.0.0.1:6060"},
		{"[::1]:9090", "[::1]:9090"},
		{"localhost:6060", ""},
		{"0.0.0.0:6060", ""},
		{"10.0.0.1:6060", ""},
		{"not-an-addr", ""},
	}
	for _, tc := range tests {
		if tc.env != "" {
			t.Setenv("FLUTICS_LOADTEST_PPROF", tc.env)
		} else {
			t.Setenv("FLUTICS_LOADTEST_PPROF", "")
		}
		if got := loadtestPprofListenAddr(); got != tc.want {
			t.Errorf("FLUTICS_LOADTEST_PPROF=%q: got %q want %q", tc.env, got, tc.want)
		}
	}
}
