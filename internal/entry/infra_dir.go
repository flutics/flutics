package entry

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/meadow-platform/meadow/internal/client"
	"github.com/meadow-platform/meadow/internal/configfile"
)

// configTarget is one document in a config directory: platform.yaml at instance
// scope, or workspaces/<slug>.yaml at workspace scope.
type configTarget struct {
	File      string
	Instance  bool
	Workspace string // tenant this file covers: --workspace for a single file, else the filename's slug
	// FromFlag marks a workspace that came from --workspace rather than from a
	// filename. A flag is an explicit instruction and outranks the document, as
	// it did before directories existed; a filename is only a default.
	FromFlag bool
}

// isDir reports whether path names a directory, so callers can keep the
// single-file behaviour untouched.
func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// collectTargets expands a path into documents. A file is a single document at
// the scope the caller asked for; a directory is platform.yaml plus every
// workspaces/*.yaml, in a stable order so a plan reads the same way twice.
func collectTargets(path, wsFlag string, instance bool) ([]configTarget, error) {
	if !isDir(path) {
		return []configTarget{{File: path, Workspace: wsFlag, Instance: instance, FromFlag: wsFlag != ""}}, nil
	}
	if instance {
		return nil, fmt.Errorf("--instance applies to a single file; a directory already carries platform.yaml for instance scope")
	}
	if wsFlag != "" {
		return nil, fmt.Errorf("--workspace applies to a single file; a directory names each tenant by its filename")
	}
	var out []configTarget
	platform := filepath.Join(path, "platform.yaml")
	if _, err := os.Stat(platform); err == nil {
		out = append(out, configTarget{File: platform, Instance: true})
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	matches, err := filepath.Glob(filepath.Join(path, "workspaces", "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	for _, m := range matches {
		out = append(out, configTarget{
			File:      m,
			Workspace: strings.TrimSuffix(filepath.Base(m), ".yaml"),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no config documents in %s: expected platform.yaml and/or workspaces/<slug>.yaml", path)
	}
	return out, nil
}

// targetWorkspace resolves the workspace a document applies to, in the order
// callers expect: --workspace wins because a flag is an explicit instruction,
// then the document's own `workspace:` key, then the filename that named the
// tenant, then the logged-in default.
func targetWorkspace(cfg *client.Config, t configTarget, b []byte) (string, error) {
	if t.Instance {
		return "", nil
	}
	if t.FromFlag {
		return t.Workspace, nil
	}
	if doc, err := configfile.Parse(b); err == nil && doc.Workspace != "" {
		return doc.Workspace, nil
	}
	if t.Workspace != "" {
		return t.Workspace, nil
	}
	return workspaceOr(cfg, "")
}

// relTarget shortens a path for plan output so a directory run reads per file.
func relTarget(base, file string) string {
	if r, err := filepath.Rel(base, file); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return file
}

// infraImportDir writes the same layout `plan`/`apply` read: platform.yaml for
// instance settings and workspaces/<slug>.yaml for every workspace the token
// can read.
func infraImportDir(dir string, c *client.Client) error {
	if err := os.MkdirAll(filepath.Join(dir, "workspaces"), 0o755); err != nil {
		return err
	}
	platformYAML, warnings, err := c.ExportConfig("", true)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	platformPath := filepath.Join(dir, "platform.yaml")
	if err := os.WriteFile(platformPath, []byte(platformYAML), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "wrote", platformPath)

	spaces, err := c.Workspaces()
	if err != nil {
		return err
	}
	wrote := 0
	for _, ws := range spaces {
		slug, _ := ws["slug"].(string)
		if slug == "" {
			continue
		}
		text, wsWarnings, err := c.ExportConfig(slug, false)
		if err != nil {
			// Reading one workspace must not abort the rest: a token scoped to
			// one tenant is the normal case.
			fmt.Fprintf(os.Stderr, "warning: skipped %s: %v\n", slug, err)
			continue
		}
		for _, w := range wsWarnings {
			fmt.Fprintln(os.Stderr, "warning:", w)
		}
		path := filepath.Join(dir, "workspaces", slug+".yaml")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "wrote", path)
		wrote++
	}
	if wrote == 0 {
		fmt.Fprintln(os.Stderr, "warning: no workspaces exported")
	}
	return nil
}
