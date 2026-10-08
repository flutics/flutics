package seed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every seeded Roadmap card must point at a real plan page and anchor.
func TestRoadmapCardsLinkToPlans(t *testing.T) {
	pages := map[string]string{}
	seen := map[string]bool{}
	for _, c := range roadmapCards {
		if c.title == "" || c.area == "" || c.status == "" || c.prio == "" {
			t.Fatalf("incomplete card %+v", c)
		}
		if seen[c.title] {
			t.Fatalf("duplicate card %q", c.title)
		}
		seen[c.title] = true
		if _, ok := roadmapOwners[c.area]; !ok {
			t.Fatalf("%s: unknown area %q", c.title, c.area)
		}
		page, ok := pages[c.plan]
		if !ok {
			b, err := os.ReadFile(filepath.Join("../../plans", c.plan+".html"))
			if err != nil {
				t.Fatalf("%s: plan %q: %v", c.title, c.plan, err)
			}
			page = string(b)
			pages[c.plan] = page
		}
		if !strings.Contains(page, `id="`+c.section+`"`) {
			t.Fatalf("%s: plans/%s.html has no #%s", c.title, c.plan, c.section)
		}
		if c.code != "" && !strings.Contains(page, c.code) {
			t.Fatalf("%s: %s not found in plans/%s.html", c.title, c.code, c.plan)
		}
	}
}
