package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRepublishJSONDefaultsEmptySummary(t *testing.T) {
	yaml := `
manifest: 1
name: Defaults
slug: defaults
tables:
  items:
    columns:
      qty: { type: int, default: 3 }
      big: { type: int, default: 5000000 }
      price: { type: number, default: 1.5 }
      active: { type: boolean, default: true }
      label: { type: text, default: "x" }
      due: { type: date, default: "2026-01-02" }
    rls: { select: "true" }
`
	m, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	mj, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := FromJSON(mj)
	if err != nil {
		t.Fatal(err)
	}
	plan := BuildPlan(stored, m, Names{Schema: "app_test", ExportSchema: "exports_app_test", Role: "app_test_rt", WorkspaceID: "00000000-0000-0000-0000-000000000099"})
	sum := plan.Summary()
	for _, line := range sum {
		if strings.HasPrefix(line, "set_default ") {
			t.Fatalf("unchanged default should not appear: %v", sum)
		}
	}
	if len(sum) != 0 {
		t.Fatalf("expected empty summary, got %v", sum)
	}
}

func TestDefaultChangeStillListed(t *testing.T) {
	oldYAML := `
manifest: 1
name: Defaults
slug: defaults
tables:
  items:
    columns:
      qty: { type: int, default: 3 }
    rls: { select: "true" }
`
	newYAML := strings.Replace(oldYAML, "default: 3", "default: 4", 1)
	oldM, _ := Parse([]byte(oldYAML))
	newM, _ := Parse([]byte(newYAML))
	plan := BuildPlan(oldM, newM, Names{Schema: "app_test", ExportSchema: "exports_app_test", Role: "app_test_rt", WorkspaceID: "00000000-0000-0000-0000-000000000099"})
	sum := plan.Summary()
	if len(sum) != 1 || !strings.Contains(sum[0], "set_default items.qty") {
		t.Fatalf("expected real default change, got %v", sum)
	}
}
