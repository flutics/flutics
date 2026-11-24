package manifest

import (
	"regexp"
	"strings"
)

// FluticsTmplRe matches {{ key }} placeholders (same as core tmplRe).
var FluticsTmplRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.:]+)\s*\}\}`)

// EmailRecipientUsesForbiddenTemplateKey reports whether raw to/cc/bcc uses args.* or user.*.
func EmailRecipientUsesForbiddenTemplateKey(raw string) bool {
	for _, m := range FluticsTmplRe.FindAllStringSubmatch(raw, -1) {
		k := m[1]
		if strings.HasPrefix(k, "args.") || strings.HasPrefix(k, "user.") {
			return true
		}
	}
	return false
}
