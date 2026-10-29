package core

import "strings"

// SafeRedirectPath returns a same-origin relative path safe to use after OAuth, or "".
func SafeRedirectPath(next string) string {
	next = strings.TrimSpace(next)
	if next == "" || !strings.HasPrefix(next, "/") {
		return ""
	}
	if strings.HasPrefix(next, "//") {
		return ""
	}
	if strings.Contains(next, "\\") || strings.Contains(next, ":") || strings.ContainsAny(next, "\r\n\t") {
		return ""
	}
	if strings.HasPrefix(next, "/login") {
		return ""
	}
	return next
}
