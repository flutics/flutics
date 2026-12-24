package scaffold_test

import (
	"testing"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/scaffold"
)

func TestScaffoldManifestValidatesClean(t *testing.T) {
	files, err := scaffold.Files("demo-app", "")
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
}
