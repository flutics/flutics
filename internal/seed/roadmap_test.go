package seed

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/roadmapseed"
)

// Every seeded Roadmap card must point at a real plan page and anchor.
func TestRoadmapCardsLinkToPlans(t *testing.T) {
	pages := map[string]string{}
	seen := map[string]bool{}
	for _, c := range roadmapseed.Cards {
		if c.Title == "" || c.Area == "" || c.Status == "" || c.Prio == "" {
			t.Fatalf("incomplete card %+v", c)
		}
		if seen[c.Title] {
			t.Fatalf("duplicate card %q", c.Title)
		}
		seen[c.Title] = true
		if _, ok := roadmapseed.OwnersByArea[c.Area]; !ok {
			t.Fatalf("%s: unknown area %q", c.Title, c.Area)
		}
		page, ok := pages[c.Plan]
		if !ok {
			b, err := os.ReadFile(filepath.Join("../../plans", c.Plan+".html"))
			if err != nil {
				t.Fatalf("%s: plan %q: %v", c.Title, c.Plan, err)
			}
			page = string(b)
			pages[c.Plan] = page
		}
		if !strings.Contains(page, `id="`+c.Section+`"`) {
			t.Fatalf("%s: plans/%s.html has no #%s", c.Title, c.Plan, c.Section)
		}
		if c.Code != "" && !strings.Contains(page, c.Code) {
			t.Fatalf("%s: %s not found in plans/%s.html", c.Title, c.Code, c.Plan)
		}
	}
}
