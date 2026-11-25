package cell

import "testing"

func TestSafeReturnPath(t *testing.T) {
	ok := map[string]string{
		"/":            "/",
		"/w/main/home": "/w/main/home",
		"/w/x?a=1":     "/w/x?a=1",
	}
	for in, want := range ok {
		got, yes := SafeReturnPath(in)
		if !yes || got != want {
			t.Fatalf("%q: got %q %v", in, got, yes)
		}
	}
	for _, bad := range []string{
		"", "w/x", "//evil.com", "/\\evil", "https://x", "/login", "/login?x=1", "/path:80",
	} {
		if _, yes := SafeReturnPath(bad); yes {
			t.Fatalf("want reject %q", bad)
		}
	}
}
