package core

import (
	"regexp"
	"strings"

	"github.com/meadow-platform/meadow/internal/manifest"
)

var rlsKindEq = regexp.MustCompile(`current_user_kind\(\)\s*=\s*'([a-z]+)'`)
var rlsKindIn = regexp.MustCompile(`current_user_kind\(\)\s+in\s*\(([^)]+)\)`)

// identityMaySelectInsertedRows reports whether RETURNING * on an insert is expected to succeed under table RLS.
func identityMaySelectInsertedRows(id *Identity, t *manifest.Table) bool {
	if t == nil {
		return true
	}
	k := id.Kind
	if k == "" || k == "internal" {
		return true
	}
	return rlsSelectAllowsKind(t.RLS.Select, k)
}

func rlsSelectAllowsKind(expr, kind string) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" || expr == "true" {
		return true
	}
	if expr == "false" {
		return false
	}
	if !strings.Contains(expr, "current_user_kind()") {
		return false
	}
	allowed := map[string]bool{}
	for _, m := range rlsKindEq.FindAllStringSubmatch(expr, -1) {
		allowed[m[1]] = true
	}
	if m := rlsKindIn.FindStringSubmatch(expr); len(m) == 2 {
		for _, part := range strings.Split(m[1], ",") {
			part = strings.TrimSpace(part)
			part = strings.Trim(part, "'")
			if part != "" {
				allowed[part] = true
			}
		}
	}
	if len(allowed) == 0 {
		return false
	}
	return allowed[kind]
}

func insertResultOK() *Result {
	return &Result{
		Columns:  []string{"ok"},
		Rows:     []map[string]any{{"ok": true}},
		RowCount: 1,
	}
}
