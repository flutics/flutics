package manifest

import (
	"regexp"
	"strings"
)

// MeadowTmplRe matches {{ key }} placeholders (same as core tmplRe).
var MeadowTmplRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.:]+)\s*\}\}`)

// EmailRecipientUsesForbiddenTemplateKey reports whether raw to/cc/bcc uses args.* or user.*.
func EmailRecipientUsesForbiddenTemplateKey(raw string) bool {
	for _, m := range MeadowTmplRe.FindAllStringSubmatch(raw, -1) {
		k := m[1]
		if strings.HasPrefix(k, "args.") || strings.HasPrefix(k, "user.") {
			return true
		}
	}
	return false
}
