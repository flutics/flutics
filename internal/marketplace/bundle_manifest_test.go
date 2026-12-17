package marketplace

import "testing"

func TestParseBundleManifest(t *testing.T) {
	man := []byte(`manifest: 1
kind: bundle
name: Suite
slug: suite
version: 1.0.0
apps:
  - flutics/a@1.0.0
  - flutics/b@2.0.0
`)
	bm, err := ParseBundleManifest(man)
	if err != nil || len(bm.Apps) != 2 || bm.Apps[0].Slug != "a" {
		t.Fatalf("%v %+v", err, bm)
	}
	dup := []byte(`manifest: 1
kind: bundle
slug: s
version: 1.0.0
apps:
  - flutics/a@1.0.0
  - flutics/a@1.0.0
`)
	if _, err := ParseBundleManifest(dup); err == nil {
		t.Fatal("want duplicate error")
	}
	dupVer := []byte(`manifest: 1
kind: bundle
slug: s
version: 1.0.0
apps:
  - flutics/a@1.0.0
  - flutics/a@2.0.0
`)
	if _, err := ParseBundleManifest(dupVer); err == nil {
		t.Fatal("want duplicate slug error")
	}
}

func TestParseAppRef(t *testing.T) {
	if _, err := ParseAppRef("bad"); err == nil {
		t.Fatal("want error")
	}
	r, err := ParseAppRef(" pub/foo@1.2.3 ")
	if err != nil || r.Publisher != "pub" || r.Slug != "foo" || r.Version != "1.2.3" {
		t.Fatalf("%v %+v", err, r)
	}
}
