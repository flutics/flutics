package core

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestOrgScopedInsertsDeclareOrgID(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	tables := orgRLSTables(t, filepath.Join(root, "internal", "db", "migrations"))
	insertRe := regexp.MustCompile("(?is)`insert into flutics\\.(\\w+)[^`]*`")
	var violations []string
	for _, scanRoot := range []string{
		"internal/core",
		"internal/storage",
		"internal/server",
		"internal/vault",
		"internal/bootstrap",
		"internal/rbac",
		"internal/cell",
	} {
		scanRoot = filepath.Join(root, scanRoot)
		filepath.WalkDir(scanRoot, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range insertRe.FindAllStringSubmatch(string(body), -1) {
				tbl := strings.ToLower(m[1])
				if !tables[tbl] {
					continue
				}
				if strings.Contains(strings.ToLower(m[0]), "org_id") {
					continue
				}
				line := 1 + strings.Count(string(body)[:strings.Index(string(body), m[0])], "\n")
				rel, _ := filepath.Rel(root, path)
				violations = append(violations, filepath.ToSlash(rel)+":"+strconv.Itoa(line)+": "+tbl)
			}
			return nil
		})
	}
	if len(violations) > 0 {
		t.Fatalf("inserts missing org_id:\n%s", strings.Join(violations, "\n"))
	}
}

func orgRLSTables(t *testing.T, migDir string) map[string]bool {
	t.Helper()
	pat := regexp.MustCompile(`(?i)create policy org_isolation on flutics\.([a-z_]+)`)
	out := map[string]bool{}
	entries, err := os.ReadDir(migDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(migDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pat.FindAllStringSubmatch(string(b), -1) {
			out[strings.ToLower(m[1])] = true
		}
	}
	return out
}
