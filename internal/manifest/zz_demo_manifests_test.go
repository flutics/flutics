package manifest

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The marketing site shows real manifests under "View manifest"
// (site/src/demo/data.ts). A demo that claims to show the manifest and shows
// syntax this package would reject is worse than no demo, so this test extracts
// those strings and parses them with the real parser.
func TestMarketingDemoManifestsParse(t *testing.T) {
	path := filepath.Join("..", "..", "site", "src", "demo", "data.ts")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("demo data not present: %v", err)
	}

	// MANIFEST entries look like:   crm: `manifest: 1 ...`
	start := regexp.MustCompile(`export const MANIFEST`).FindIndex(src)
	if start == nil {
		t.Fatal("MANIFEST block not found in demo data")
	}
	re := regexp.MustCompile("(?ms)^  (\\w+): `(.*?)`")
	matches := re.FindAllSubmatch(src[start[0]:], -1)
	if len(matches) == 0 {
		t.Fatal("no manifest strings found")
	}

	for _, m := range matches {
		name := string(m[1])
		body := m[2]
		t.Run(name, func(t *testing.T) {
			parsed, err := Parse([]byte(body))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if res := Validate(parsed); res != nil {
				for _, e := range res.Errors {
					t.Errorf("%s: %s", e.Path, e.Message)
				}
			}
		})
	}
}
