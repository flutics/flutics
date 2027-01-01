package scaffold_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/bundler"
	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/scaffold"
)

func TestScaffoldManifestValidatesClean(t *testing.T) {
	templates := append([]string{""}, scaffold.TemplateNames()...)
	for _, tmpl := range templates {
		t.Run(templateLabel(tmpl), func(t *testing.T) {
			files, err := scaffold.Files("demo-app", "Demo App", tmpl)
			if err != nil {
				t.Fatal(err)
			}
			yaml, ok := files["flutics.yaml"]
			if !ok {
				t.Fatal("missing flutics.yaml")
			}
			m, err := manifest.Parse([]byte(yaml))
			if err != nil {
				t.Fatal(err)
			}
			r := manifest.Validate(m)
			if !r.OK() {
				t.Fatalf("errors: %v", r.Errors)
			}
			if len(r.Warnings) != 0 {
				t.Fatalf("warnings: %v", r.Warnings)
			}
			typings, ok := files["src/flutics-env.d.ts"]
			if !ok {
				t.Fatal("missing src/flutics-env.d.ts")
			}
			if !strings.Contains(typings, "declare module '@flutics/sdk'") {
				t.Fatal("scaffold should declare @flutics/sdk types")
			}
			if _, ok := files["src/main.tsx"]; !ok {
				t.Fatal("missing src/main.tsx")
			}
		})
	}
}

func TestScaffoldDefaultMainPatterns(t *testing.T) {
	files, err := scaffold.Files("demo-app", "", "")
	if err != nil {
		t.Fatal(err)
	}
	main := files["src/main.tsx"]
	for _, needle := range []string{"Drawer", "Segmented", "Statistic", "theme.useToken", "list_items"} {
		if !strings.Contains(main, needle) {
			t.Fatalf("main.tsx should include %q", needle)
		}
	}
}

func TestScaffoldBundles(t *testing.T) {
	templates := append([]string{""}, scaffold.TemplateNames()...)
	for _, tmpl := range templates {
		t.Run(templateLabel(tmpl), func(t *testing.T) {
			files, err := scaffold.Files("demo-app", "Demo App", tmpl)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, body := range files {
				full := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := bundler.Build(dir, true); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func templateLabel(tmpl string) string {
	if tmpl == "" {
		return "default"
	}
	return tmpl
}
