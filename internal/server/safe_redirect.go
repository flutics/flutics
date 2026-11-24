package server

import "github.com/flutics/flutics/internal/core"

// SafeRedirectPath returns a same-origin relative path safe to use after login, or "".
func SafeRedirectPath(next string) string {
	return core.SafeRedirectPath(next)
}
