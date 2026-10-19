package config

import "testing"

func TestResolveRateLimitBackend(t *testing.T) {
	cases := []struct {
		env, backend, redis string
		want                string
	}{
		{"", "auto", "", "memory"},
		{"production", "auto", "", "postgres"},
		{"production", "auto", "redis://x", "redis"},
		{"production", "memory", "", "memory"},
		{"", "postgres", "", "postgres"},
	}
	for _, tc := range cases {
		cfg := Config{Env: tc.env, RateLimitBackend: tc.backend, RedisURL: tc.redis}
		if got := ResolveRateLimitBackend(cfg); got != tc.want {
			t.Fatalf("%+v: got %q want %q", tc, got, tc.want)
		}
	}
}
