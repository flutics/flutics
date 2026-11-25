package cell

import "strings"

// SafeReturnPath validates a same-origin relative path for post-handoff redirect.
func SafeReturnPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return "", false
	}
	if strings.HasPrefix(raw, "//") {
		return "", false
	}
	if strings.Contains(raw, "\\") || strings.Contains(raw, ":") {
		return "", false
	}
	if strings.ContainsAny(raw, "\r\n\t") {
		return "", false
	}
	if strings.HasPrefix(raw, "/login") {
		return "", false
	}
	return raw, true
}
