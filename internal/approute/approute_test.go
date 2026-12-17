package approute

import "testing"

func TestBuildAppRoute(t *testing.T) {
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
		if got := Build("acme", "tracker", c.appPath, c.focus); got != c.pathname {
			t.Fatalf("build %q: got %q want %q", c.pathname, got, c.pathname)
		}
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
