// Package scaffold generates a starter Flutics app.
package scaffold

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed sdk.d.ts
var sdkDTS []byte

var slugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

// Files returns the starter files for an app, keyed by relative path.
// template is optional ("" = default decision-queue starter); an unknown name returns an error listing the valid ones.
func Files(slug, name, template string) (map[string]string, error) {
	if !slugRe.MatchString(slug) {
		return nil, fmt.Errorf("slug %q must be lowercase letters, digits and dashes (3-50 chars)", slug)
	}
	if name == "" {
		parts := strings.Split(slug, "-")
		for i, p := range parts {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
		name = strings.Join(parts, " ")
	}
	manifest, main, err := templateContent(template)
	if err != nil {
		return nil, err
	}
	r := strings.NewReplacer("{{slug}}", slug, "{{name}}", name)
	return map[string]string{
		"flutics.yaml":         r.Replace(manifest),
		"src/main.tsx":         r.Replace(main),
		"tsconfig.json":        tsconfigTmpl,
		"src/flutics-env.d.ts": SDKTypes,
		".gitignore":           "dist/\nnode_modules/\n",
	}, nil
}

// Write creates the files under dir, refusing to overwrite existing ones.
func Write(dir, slug, name, template string) ([]string, error) {
	files, err := Files(slug, name, template)
	if err != nil {
		return nil, err
	}
	for p := range files {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			return nil, fmt.Errorf("%s already exists", filepath.Join(dir, p))
		}
	}
	out := []string{}
	for _, p := range []string{"flutics.yaml", "src/main.tsx", "src/flutics-env.d.ts", "tsconfig.json", ".gitignore"} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(full, []byte(files[p]), 0o644); err != nil {
			return nil, err
		}
		out = append(out, full)
	}
	return out, nil
}

const tsconfigTmpl = `{
  "compilerOptions": {
    "target": "ES2020",
    "module": "ESNext",
    "moduleResolution": "Bundler",
    "jsx": "react-jsx",
    "strict": true,
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["src"]
}
`

// SDKTypes describes @flutics/sdk for editors; the runtime comes from the toolchain import map.
var SDKTypes = wrapSDKTypes(string(sdkDTS))

func wrapSDKTypes(moduleBody string) string {
	body := strings.TrimRight(moduleBody, "\n")
	body = strings.Replace(body, "declare const flutics", "const flutics", 1)
	var indented strings.Builder
	indented.WriteString("declare module '@flutics/sdk' {\n")
	for line := range strings.SplitSeq(body, "\n") {
		if line == "" {
			indented.WriteByte('\n')
			continue
		}
		indented.WriteString("  ")
		indented.WriteString(line)
		indented.WriteByte('\n')
	}
	indented.WriteString("}\n")
	return indented.String()
}
