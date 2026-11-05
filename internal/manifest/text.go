package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

// Description limits for agent-facing text (tool and argument descriptions).
const (
	MaxDescription      = 500
	MaxArgDescription   = 300
	MaxToolNameLength   = 64
	ToolNameHashLength  = 6
	ToolNamePrefixBytes = 57
)

var (
	htmlTagRe  = regexp.MustCompile(`<[^>]*>`)
	markdownRe = regexp.MustCompile("`+|[*_]{2,}|\\[([^\\]]*)\\]\\([^)]*\\)")
	spaceRe    = regexp.MustCompile(`\s+`)
)

// SanitizeDescription turns builder-authored text into something safe to show
// to an agent: control characters and markup are removed, whitespace is
// collapsed and the result is truncated to max runes.
func SanitizeDescription(s string, max int) string {
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = markdownRe.ReplaceAllString(s, "$1")
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			if r == '\n' || r == '\t' {
				b.WriteRune(' ')
			}
			continue
		}
		b.WriteRune(r)
	}
	s = spaceRe.ReplaceAllString(b.String(), " ")
	s = strings.TrimSpace(s)
	if max > 0 {
		runes := []rune(s)
		if len(runes) > max {
			s = strings.TrimSpace(string(runes[:max]))
		}
	}
	return s
}

// AgentToolName returns the MCP tool name for an app query or action. Names
// longer than the common 64-character client limit are shortened to 57
// characters plus "_" and a 6-character hash of the full name.
func AgentToolName(appSlug, id string) string {
	full := appSlug + "__" + id
	if len(full) <= MaxToolNameLength {
		return full
	}
	h := sha256.Sum256([]byte(full))
	sum := hex.EncodeToString(h[:])
	prefix := full
	if len(prefix) > ToolNamePrefixBytes {
		prefix = prefix[:ToolNamePrefixBytes]
	}
	return prefix + "_" + sum[:ToolNameHashLength]
}
