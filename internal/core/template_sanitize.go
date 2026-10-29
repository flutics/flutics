package core

import "strings"

// sanitizeTemplateValue breaks accidental {{…}} in user-controlled values so they
// are not interpreted as Meadow template placeholders at render or delivery time.
func sanitizeTemplateValue(s string) string {
	if !strings.Contains(s, "{{") && !strings.Contains(s, "}}") {
		return s
	}
	s = strings.ReplaceAll(s, "{{", "{\u200c{")
	s = strings.ReplaceAll(s, "}}", "}\u200c}")
	return s
}

func sanitizeTemplateMap(vals map[string]string) map[string]string {
	if len(vals) == 0 {
		return vals
	}
	out := make(map[string]string, len(vals))
	for k, v := range vals {
		if strings.HasPrefix(k, "args.") || strings.HasPrefix(k, "user.") {
			out[k] = sanitizeTemplateValue(v)
		} else {
			out[k] = v
		}
	}
	return out
}
