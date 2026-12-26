package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillFluticsAppBuilderExample(t *testing.T) {
	md, err := os.ReadFile(filepath.Join("..", "..", "skills", "flutics-app-builder", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	yaml := firstYAMLFence(string(md))
	if !strings.HasPrefix(strings.TrimSpace(yaml), "manifest: 1") {
		t.Fatal("expected first yaml fence to be the full-manifest example")
	}
	m, err := Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	r := Validate(m)
	if !r.OK() {
		t.Fatalf("errors: %v", r.Errors)
	}
}

func TestSkillFluticsAppBuilderExporterExample(t *testing.T) {
	md, err := os.ReadFile(filepath.Join("..", "..", "skills", "flutics-app-builder", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	block := yamlFenceContaining(string(md), "# exporter: crm")
	if block == "" {
		t.Fatal("expected exporter: crm yaml block")
	}
	block = strings.TrimPrefix(block, "# exporter: crm\n")
	src := "manifest: 1\nname: CRM\nslug: crm\nversion: 0.1.0\ntoolchain: \"2026.10\"\n" + block
	if _, err := Parse([]byte(src)); err != nil {
		t.Fatal(err)
	}
	// Validate skipped: the excerpt shows exports only (no deals table).
}

func firstYAMLFence(md string) string {
	return yamlFenceContaining(md, "")
}

func yamlFenceContaining(md, needle string) string {
	const open = "```yaml\n"
	for {
		i := strings.Index(md, open)
		if i < 0 {
			return ""
		}
		rest := md[i+len(open):]
		j := strings.Index(rest, "\n```")
		if j < 0 {
			return ""
		}
		block := rest[:j]
		if needle == "" || strings.Contains(block, needle) {
			return block
		}
		md = rest[j+4:]
	}
}
