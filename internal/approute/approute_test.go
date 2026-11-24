package approute

import "testing"

func TestParseBuildAppRoute(t *testing.T) {
	cases := []struct {
		pathname string
		focus    bool
		appPath  string
	}{
		{"/w/acme/apps/tracker", false, "/"},
		{"/w/acme/apps/tracker/issue/TST-42", false, "/issue/TST-42"},
		{"/w/acme/apps/tracker/view/board", false, "/view/board"},
		{"/w/acme/apps/tracker/focus", true, "/"},
		{"/w/acme/apps/tracker/focus/issue/TST-42", true, "/issue/TST-42"},
	}
	for _, c := range cases {
		got, ok := Parse(c.pathname, "acme", "tracker")
		if !ok {
			t.Fatalf("parse %q", c.pathname)
		}
		if got.Focus != c.focus || got.Path != c.appPath {
			t.Fatalf("%q: got focus=%v path=%q", c.pathname, got.Focus, got.Path)
		}
		if Build("acme", "tracker", c.appPath, c.focus) != c.pathname {
			t.Fatalf("build roundtrip %q", c.pathname)
		}
	}
	if _, ok := Parse("/w/acme/home", "acme", "tracker"); ok {
		t.Fatal("expected no match for home")
	}
}

func TestShellURLPublicOrigin(t *testing.T) {
	const want = "https://flutics.example.com/w/acme-sales/apps/my-app"
	if got := ShellURL("https://flutics.example.com/", "acme-sales", "my-app"); got != want {
		t.Fatalf("ShellURL: %q want %q", got, want)
	}
	if got := PublicShellURL("https://flutics.example.com/", "acme-sales", "my-app"); got != "https://flutics.example.com/p/acme-sales/my-app" {
		t.Fatalf("PublicShellURL: %q", got)
	}
}
