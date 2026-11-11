package manifest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

// The marketing site shows real manifests under "View manifest"
// (site/src/demo/data.ts). A demo that claims to show the manifest and shows
// syntax this package would reject is worse than no demo, so this test extracts
// those strings and parses them with the real parser.
//
// It asserts the exact expected set: if a manifest is renamed, removed or stops
// matching the extraction pattern, the test fails instead of passing over
// nothing.
func TestMarketingDemoManifestsParse(t *testing.T) {
	path := filepath.Join("..", "..", "site", "src", "demo", "data.ts")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read demo data: %v", err)
	}

	start := regexp.MustCompile(`export const MANIFEST`).FindIndex(src)
	if start == nil {
		t.Fatal("MANIFEST block not found in demo data")
	}
	// MANIFEST entries look like:   crm: `manifest: 1 ...`
	// Deliberately literal: exactly two leading spaces, keys of word characters,
	// and no backtick inside a body (one would end the capture early). A change
	// that breaks this shows up as a count mismatch below, not a silent skip.
	re := regexp.MustCompile("(?ms)^  (\\w+): `(.*?)`")
	matches := re.FindAllSubmatch(src[start[0]:], -1)

	// Every app shown in the demo must ship a manifest, and this is the list.
	want := []string{"catalog", "crm", "revenue", "tickets"}
	found := make([]string, 0, len(matches))
	bodies := make(map[string]string, len(matches))
	for _, m := range matches {
		name := string(m[1])
		found = append(found, name)
		bodies[name] = string(m[2])
	}
	sort.Strings(found)
	if len(found) != len(want) {
		t.Fatalf("extracted %d manifests %v, want %d %v", len(found), found, len(want), want)
	}
	for i, name := range want {
		if found[i] != name {
			t.Fatalf("extracted %v, want %v", found, want)
		}
	}

	for _, name := range want {
		t.Run(name, func(t *testing.T) {
			parsed, err := Parse([]byte(bodies[name]))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if res := Validate(parsed); !res.OK() {
				for _, e := range res.Errors {
					t.Errorf("%s: %s", e.Path, e.Message)
				}
			}
		})
	}
}
