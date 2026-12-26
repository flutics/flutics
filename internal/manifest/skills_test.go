package manifest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var (
	skillNameRe     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	markdownLinkRe  = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	externalLinkRe  = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*:|#|//)`)
	hygienePatterns = []struct {
		re     *regexp.Regexp
		reason string
	}{
		{regexp.MustCompile(`(?i)\bmeadow\b`), "legacy product name"},
		{regexp.MustCompile(`(?i)\bmdw-\d+`), "internal issue id"},
		{regexp.MustCompile(`(?i)\.internal\b`), "internal hostname"},
		{regexp.MustCompile(`(?i)@(?:gmail|outlook|hotmail|yahoo|proton)\.`), "personal email domain"},
	}
)

func skillFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no skills/*/SKILL.md found")
	}
	return files
}

func TestSkills(t *testing.T) {
	for _, file := range skillFiles(t) {
		dir := filepath.Dir(file)
		slug := filepath.Base(dir)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		md := string(raw)

		// Frontmatter: YAML between leading --- delimiters with name + description.
		body, ok := strings.CutPrefix(md, "---\n")
		if !ok {
			t.Fatalf("%s: missing leading YAML frontmatter", slug)
		}
		fm, rest, ok := strings.Cut(body, "\n---\n")
		if !ok {
			t.Fatalf("%s: unterminated YAML frontmatter", slug)
		}
		var meta struct {
			Name        string `yaml:"name"`
			Description string `yaml:"description"`
		}
		if err := yaml.Unmarshal([]byte(fm), &meta); err != nil {
			t.Fatalf("%s: invalid frontmatter: %v", slug, err)
		}
		if meta.Name != slug || !skillNameRe.MatchString(meta.Name) {
			t.Fatalf("%s: frontmatter name %q must match folder name", slug, meta.Name)
		}
		if strings.TrimSpace(meta.Description) == "" {
			t.Fatalf("%s: frontmatter description is empty", slug)
		}
		if len([]rune(meta.Description)) > 1024 {
			t.Fatalf("%s: description longer than 1024 characters", slug)
		}
		if strings.TrimSpace(rest) == "" {
			t.Fatalf("%s: empty skill body", slug)
		}

		// Concise: a skill should stay readable in one context window.
		if len(raw) > 20_000 {
			t.Fatalf("%s: SKILL.md is %d bytes (max 20000); trim it", slug, len(raw))
		}
		if lines := strings.Count(md, "\n") + 1; lines > 300 {
			t.Fatalf("%s: SKILL.md is %d lines (max 300); trim it", slug, lines)
		}

		// Hygiene: no personal, legacy or internal names in the pack.
		for _, h := range hygienePatterns {
			if m := h.re.FindString(md); m != "" {
				t.Fatalf("%s: %s (%q) is not allowed in a skill", slug, h.reason, m)
			}
		}
	}

	// Every relative Markdown link in the skills directory resolves.
	all, err := filepath.Glob(filepath.Join("..", "..", "skills", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	nested, err := filepath.Glob(filepath.Join("..", "..", "skills", "*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	all = append(all, nested...)
	sort.Strings(all)
	for _, file := range all {
		dir := filepath.Dir(file)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range markdownLinkRe.FindAllStringSubmatch(string(raw), -1) {
			target := strings.Trim(m[1], "<>")
			if externalLinkRe.MatchString(target) || target == "" {
				continue
			}
			path, _, _ := strings.Cut(target, "#")
			if path == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); err != nil {
				t.Fatalf("%s: broken relative link %q", filepath.Base(file), target)
			}
		}
	}
}

func TestSkillFluticsAppBuilderMarketplaceDocs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "flutics-app-builder", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(raw)
	for _, needle := range []string{
		"--marketplace", "--unlisted", "--marketplace-url", "--summary",
		"--category", "--description", "--screenshot", "FLUTICS_MARKETPLACE_TOKEN", "flutics-bundle.yaml",
	} {
		if !strings.Contains(md, needle) {
			t.Fatalf("SKILL.md missing %q", needle)
		}
	}
}
