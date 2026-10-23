package updater

import (
	"regexp"
	"strings"

	"github.com/meadow-platform/meadow/internal/core"
)

var (
	rePGURL      = regexp.MustCompile(`(?i)\bpostgres(?:ql)?://[^\s'"]+`)
	rePasswordKV = regexp.MustCompile(`(?i)\bpassword\s*=\s*[^\s'"]+`)
)

func pgDumpFailure(stderr []byte) error {
	msg := formatPgDumpMessage(stderr)
	if msg == "" {
		msg = "database backup failed before update"
	}
	return &core.Error{Status: 500, Code: "internal_error", Msg: msg}
}

func formatPgDumpMessage(stderr []byte) string {
	s := redactSecrets(strings.TrimSpace(string(stderr)))
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "error") || strings.Contains(lower, "fatal") {
			return trimMsg(line)
		}
	}
	return trimMsg(lines[len(lines)-1])
}

func redactSecrets(s string) string {
	s = rePGURL.ReplaceAllString(s, "postgres://***")
	s = rePasswordKV.ReplaceAllString(s, "password=***")
	return s
}

func trimMsg(s string) string {
	const max = 500
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
