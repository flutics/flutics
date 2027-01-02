package scaffold

import (
	"embed"
	"fmt"
	"slices"
	"strings"
)

// templates/<name>/ holds flutics.yaml and main.tsx; {{name}} and {{slug}} are replaced.
//
//go:embed templates
var templateFS embed.FS

const defaultTemplate = "default"

// TemplateNames lists optional starter templates (default init omits --template).
func TemplateNames() []string {
	entries, err := templateFS.ReadDir("templates")
	if err != nil {
		panic(err) // embedded at build time
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Name() != defaultTemplate {
			names = append(names, e.Name())
		}
	}
	return names
}

func templateContent(name string) (manifest, main string, err error) {
	if name == "" {
		name = defaultTemplate
	} else if !slices.Contains(TemplateNames(), name) {
		return "", "", fmt.Errorf("unknown template %q; valid: %s", name, strings.Join(TemplateNames(), ", "))
	}
	m, err := templateFS.ReadFile("templates/" + name + "/flutics.yaml")
	if err != nil {
		return "", "", err
	}
	t, err := templateFS.ReadFile("templates/" + name + "/main.tsx")
	if err != nil {
		return "", "", err
	}
	return string(m), string(t), nil
}
