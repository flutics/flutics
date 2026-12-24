package main

import (
	"strings"
	"testing"
)

func TestIssueLine(t *testing.T) {
	if got := issueLine("✗", "", "queries.list_items.limts: unknown key"); got != "  ✗ queries.list_items.limts: unknown key" {
		t.Fatalf("empty path: got %q", got)
	}
	if got := issueLine("✗", "queries.list_items.limts", "unknown key"); got != "  ✗ queries.list_items.limts: unknown key" {
		t.Fatalf("non-empty path: got %q", got)
	}
	if got := issueLine("!", "", "hint"); got != "  ! hint" {
		t.Fatalf("warning empty path: got %q", got)
	}
}

// Hard-coded mirror of the commands in skills/flutics-cli-publish/SKILL.md; update both together.
func TestUsageListsVerifiedCLICommands(t *testing.T) {
	for _, word := range []string{
		"login", "logout", "whoami", "workspace", "use", "workspaces", "init",
		"validate", "build", "dev", "publish", "apply", "infra", "users", "apps",
		"tokens", "query", "action", "mcp", "version",
	} {
		if !strings.Contains(usage, "\n  flutics "+word+" ") && !strings.Contains(usage, "\n  flutics "+word+"\n") {
			t.Fatalf("usage missing command word %q", word)
		}
	}
}
