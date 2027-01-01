package typecheck

import (
	"fmt"

	"github.com/flutics/flutics/internal/manifest"
)

// IssuesFromAny decodes errors or warnings from a validate/publish report value.
func IssuesFromAny(v any) []manifest.Issue {
	switch x := v.(type) {
	case []manifest.Issue:
		return append([]manifest.Issue(nil), x...)
	case []any:
		out := make([]manifest.Issue, 0, len(x))
		for _, item := range x {
			switch m := item.(type) {
			case manifest.Issue:
				out = append(out, m)
			case map[string]any:
				out = append(out, manifest.Issue{
					Path:    fmt.Sprint(m["path"]),
					Message: fmt.Sprint(m["message"]),
				})
			}
		}
		return out
	default:
		return nil
	}
}

func mergeIssues(existing any, add []manifest.Issue) any {
	if len(add) == 0 {
		return existing
	}
	cur := IssuesFromAny(existing)
	return append(cur, add...)
}

// MergePublishValidation adds frontend warnings to a publish API result's
// validation.warnings (MCP publish_app), preserving JSON-decoded []any values.
func MergePublishValidation(res map[string]any, tc map[string]any) {
	if res == nil {
		return
	}
	val, ok := res["validation"].(map[string]any)
	if !ok {
		val = map[string]any{"ok": true, "errors": []manifest.Issue{}, "warnings": []manifest.Issue{}}
		res["validation"] = val
	}
	add := IssuesFromAny(tc["warnings"])
	if len(add) == 0 {
		return
	}
	val["warnings"] = mergeIssues(val["warnings"], add)
}
