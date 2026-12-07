package metrics

import "testing"

func TestUnauthorizedMetrics(t *testing.T) {
	cases := []struct {
		enabled      bool
		want, header string
		denied       bool
	}{
		{false, "", "", true},
		{true, "", "", false},
		{true, "tok", "Bearer tok", false},
		{true, "tok", "Bearer nope", true},
		{true, "tok", "Bearer tok2", true},
		{true, "tok", "tok", true},
		{true, "tok", "", true},
	}
	for _, c := range cases {
		if got := UnauthorizedMetrics(c.enabled, c.want, c.header); got != c.denied {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}
