package typecheck

import (
	"encoding/json"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

func TestIssuesFromAnyJSONRoundTrip(t *testing.T) {
	t.Parallel()
	orig := []manifest.Issue{
		{Path: "flutics.yaml", Message: "server warning"},
		{Path: "queries.list.limit", Message: "missing description"},
	}
	got := decodeIssuesJSON(orig)
	if len(got) != len(orig) {
		t.Fatalf("got %d issues, want %d", len(got), len(orig))
	}
	for i := range orig {
		if got[i].Path != orig[i].Path || got[i].Message != orig[i].Message {
			t.Fatalf("[%d] got %+v want %+v", i, got[i], orig[i])
		}
	}
}

func TestMergePublishValidationPreservesServerWarnings(t *testing.T) {
	t.Parallel()
	res := map[string]any{
		"validation": map[string]any{
			"ok": true,
			"errors": []any{
				map[string]any{"path": "flutics.yaml", "message": "manifest error"},
			},
			"warnings": []any{
				map[string]any{"path": "flutics.yaml", "message": "server warning"},
			},
		},
	}
	tc := map[string]any{
		"warnings": []manifest.Issue{
			{Path: "src/main.tsx:2:10", Message: "bad field (TS2339)"},
		},
	}
	MergePublishValidation(res, tc)
	val := res["validation"].(map[string]any)
	b, err := json.Marshal(val)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]any
	if err := json.Unmarshal(b, &round); err != nil {
		t.Fatal(err)
	}
	warns := IssuesFromAny(round["warnings"])
	if len(warns) != 2 {
		t.Fatalf("warnings: %+v", warns)
	}
	if warns[0].Message != "server warning" || warns[1].Message != "bad field (TS2339)" {
		t.Fatalf("order/content: %+v", warns)
	}
	errs := IssuesFromAny(round["errors"])
	if len(errs) != 1 || errs[0].Message != "manifest error" {
		t.Fatalf("errors: %+v", errs)
	}
}

func TestMergePublishValidationPrintIssuesShape(t *testing.T) {
	t.Parallel()
	res := map[string]any{
		"validation": map[string]any{
			"ok":       true,
			"warnings": []any{map[string]any{"path": "a", "message": "one"}},
		},
	}
	MergePublishValidation(res, map[string]any{
		"warnings": []manifest.Issue{{Path: "b", Message: "two"}},
	})
	val := res["validation"].(map[string]any)
	b, _ := json.Marshal(map[string]any{"errors": val["errors"], "warnings": val["warnings"]})
	var printed struct {
		Warnings []struct{ Path, Message string }
	}
	if json.Unmarshal(b, &printed) != nil || len(printed.Warnings) != 2 {
		t.Fatalf("printIssues shape: %s", b)
	}
}

// decodeIssuesJSON simulates an API/MCP JSON round trip on issue slices.
func decodeIssuesJSON(v any) []manifest.Issue {
	b, err := json.Marshal(map[string]any{"warnings": v})
	if err != nil {
		return nil
	}
	var wrap map[string]any
	if json.Unmarshal(b, &wrap) != nil {
		return nil
	}
	return IssuesFromAny(wrap["warnings"])
}
