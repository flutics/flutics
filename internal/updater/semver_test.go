package updater

import "testing"

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.2.0", 0},
		{"1.2.1", "1.2.0", 1},
		{"1.1.9", "1.2.0", -1},
		{"v2.0.0", "1.9.9", 1},
	}
	for _, c := range cases {
		if got := compareSemver(c.a, c.b); got != c.want {
			t.Fatalf("%s vs %s: got %d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestNewestInMajor(t *testing.T) {
	tags := []string{"latest", "1", "1.2", "1.2.0", "1.2.1", "1.3.0", "2.0.0", "not-a-tag"}
	if got := newestInMajor(tags, "1.1.0"); got != "1.3.0" {
		t.Fatalf("got %q", got)
	}
	if got := newestInMajor(tags, "2.0.0"); got != "2.0.0" {
		t.Fatalf("got %q", got)
	}
}

func TestParseSemverRejectsPartial(t *testing.T) {
	if _, _, _, ok := parseSemver("1.2"); ok {
		t.Fatal("expected false")
	}
}
