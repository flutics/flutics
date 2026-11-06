package core

import "testing"

func TestRlsSelectAllowsKind(t *testing.T) {
	cases := []struct {
		expr, kind string
		want       bool
	}{
		{"", "anonymous", true},
		{"true", "anonymous", true},
		{"false", "anonymous", false},
		{"current_user_kind() = 'internal'", "internal", true},
		{"current_user_kind() = 'internal'", "anonymous", false},
		{"current_user_kind() = 'internal'", "shared", false},
		{"current_user_kind() in ('internal', 'external')", "external", true},
		{"has_group('it')", "anonymous", false},
	}
	for _, c := range cases {
		if got := rlsSelectAllowsKind(c.expr, c.kind); got != c.want {
			t.Fatalf("%q kind=%s: want %v got %v", c.expr, c.kind, c.want, got)
		}
	}
}
