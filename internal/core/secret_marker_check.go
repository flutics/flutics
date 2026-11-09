package core

import (
	"regexp"
	"strings"
)

// secretMarkerRe matches a secret placeholder with any internal whitespace, the
// same shapes tmplRe resolves.
var secretMarkerRe = regexp.MustCompile(`\{\{\s*secret:`)

// secretMarkerIn reports whether s carries a secret placeholder. Used to stop a
// rendered value from smuggling one into a message that the send-time resolver
// would then expand.
func secretMarkerIn(s string) bool {
	return secretMarkerRe.MatchString(strings.TrimSpace(s))
}
