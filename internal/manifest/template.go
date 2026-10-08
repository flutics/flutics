package manifest

import (
	"fmt"
	"regexp"
	"strings"
)

// Templates are used in automation args, composite step args and emit payloads:
// "{{ payload.company }}" or "Onboard {{ payload.company }}". A string that is
// exactly one template keeps the value's type (number, bool, object, null);
// otherwise values are interpolated as text. Missing paths resolve to null, and
// a null top-level argument is omitted so optional args and defaults apply.

var tmplRe = regexp.MustCompile(`\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z0-9_]+)*)\s*\}\}`)
var tmplWhole = regexp.MustCompile(`^\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z0-9_]+)*)\s*\}\}$`)

// Lookup resolves a dotted path in nested maps.
func Lookup(ctx map[string]any, path string) any {
	var cur any = ctx
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

// Render resolves templates in v (strings, maps and lists, recursively).
func Render(v any, ctx map[string]any) any {
	switch x := v.(type) {
	case string:
		if m := tmplWhole.FindStringSubmatch(strings.TrimSpace(x)); m != nil {
			return Lookup(ctx, m[1])
		}
		if !strings.Contains(x, "{{") {
			return x
		}
		return tmplRe.ReplaceAllStringFunc(x, func(s string) string {
			val := Lookup(ctx, tmplRe.FindStringSubmatch(s)[1])
			if val == nil {
				return ""
			}
			return fmt.Sprint(val)
		})
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = Render(e, ctx)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = Render(e, ctx)
		}
		return out
	}
	return v
}

// RenderArgs renders an args map and drops keys that resolve to null.
func RenderArgs(args map[string]any, ctx map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		if r := Render(v, ctx); r != nil {
			out[k] = r
		}
	}
	return out
}

// TemplateRefs returns every path referenced by templates in v.
func TemplateRefs(v any) []string {
	out := []string{}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for _, m := range tmplRe.FindAllStringSubmatch(x, -1) {
				out = append(out, m[1])
			}
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

// checkRefs reports template paths whose root is not in roots.
func checkRefs(r *Result, path string, v any, roots ...string) {
	if s, ok := v.(string); ok && strings.Contains(s, "{{") && len(tmplRe.FindAllString(s, -1)) != strings.Count(s, "{{") {
		r.err(path, "invalid template %q (use {{ path.to.value }})", s)
	}
	for _, ref := range TemplateRefs(v) {
		root := strings.SplitN(ref, ".", 2)[0]
		if !contains(roots, root) {
			r.err(path, "template {{ %s }}: unknown root %q (use %s)", ref, root, strings.Join(roots, ", "))
		}
	}
}
