package scaffold

import (
	"embed"
	"fmt"
	"slices"
	"strings"
)

// templates/<name>/ holds flutics.yaml, main.tsx and other sources; {{name}} and {{slug}} are replaced.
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

// templateFiles returns the files of one template, keyed by their path in the app: flutics.yaml, and its sources under src/.
func templateFiles(name string) (map[string]string, error) {
	if name == "" {
		name = defaultTemplate
	} else if !slices.Contains(TemplateNames(), name) {
		return nil, fmt.Errorf("unknown template %q; valid: %s", name, strings.Join(TemplateNames(), ", "))
	}
	entries, err := templateFS.ReadDir("templates/" + name)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for _, e := range entries {
		b, err := templateFS.ReadFile("templates/" + name + "/" + e.Name())
		if err != nil {
			return nil, err
		}
		p := e.Name()
		if p != "flutics.yaml" {
			p = "src/" + p
		}
		files[p] = string(b)
	}
	return files, nil
}
