package bundler

import (
	"strings"
	"testing"
)

func TestBuildFiles(t *testing.T) {
	out, err := BuildFiles(map[string]string{
		"src/main.tsx":     `import { Button } from 'antd'; import { label } from './lib/label'; export default function App() { return <Button>{label}</Button>; }`,
		"src/lib/label.ts": `export const label = 'Hello';`,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "Hello") || !strings.Contains(string(out), `from"antd"`) && !strings.Contains(string(out), `from "antd"`) {
		t.Fatalf("bundle: %s", out)
	}
}

// Sources can never pull files from the server's filesystem.
func TestBuildFilesStaysInMemory(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"parent import":  {"src/main.tsx": `import x from '../../../../etc/passwd'; export default x`},
		"absolute":       {"src/main.tsx": `import x from '/etc/passwd'; export default x`},
		"bare package":   {"src/main.tsx": `import fs from 'fs'; export default fs`},
		"dotdot in name": {"src/main.tsx": `export default 1`, "../secret.ts": `x`},
		"no entry":       {"src/other.tsx": `export default 1`},
	} {
		if _, err := BuildFiles(files, false); err == nil {
			t.Errorf("%s: build should fail", name)
		}
	}
}
