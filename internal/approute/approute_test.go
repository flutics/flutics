package approute

import "testing"

func TestParseBuildAppRoute(t *testing.T) {
	cases := []struct {
		pathname string
		focus    bool
		appPath  string
	}{
		{"/w/acme/apps/roadmap", false, "/"},
		{"/w/acme/apps/roadmap/issue/MDW-42", false, "/issue/MDW-42"},
		{"/w/acme/apps/roadmap/view/board", false, "/view/board"},
		{"/w/acme/apps/roadmap/focus", true, "/"},
		{"/w/acme/apps/roadmap/focus/issue/MDW-42", true, "/issue/MDW-42"},
	}
	for _, c := range cases {
		got, ok := Parse(c.pathname, "acme", "roadmap")
		if !ok {
			t.Fatalf("parse %q", c.pathname)
		}
		if got.Focus != c.focus || got.Path != c.appPath {
			t.Fatalf("%q: got focus=%v path=%q", c.pathname, got.Focus, got.Path)
		}
		if Build("acme", "roadmap", c.appPath, c.focus) != c.pathname {
			t.Fatalf("build roundtrip %q", c.pathname)
		}
	}
	if _, ok := Parse("/w/acme/home", "acme", "roadmap"); ok {
		t.Fatal("expected no match for home")
	}
}
