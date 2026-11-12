package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/meadow-platform/meadow/internal/client"
	"github.com/meadow-platform/meadow/internal/configfile"
	"golang.org/x/term"
)

// exitError tells main to exit with a status after the command has already
// explained the outcome itself.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

const infraStarterYAML = `# Declarative Meadow configuration. Apply with "meadow infra plan" and
# "meadow infra apply"; import the current state with "meadow infra import".
apiVersion: meadow/v1
#
# workspace: main
#
# roles:
#   - name: Support
#     description: Handles customer cases
#     permissions: [apps:read, apps:execute]
#
# groups:
#   - name: support
#     description: Support team
#     roles: [Support]
#     members: [ana@example.com]
#
# settings:
#   agent:
#     budget_per_hour: 600
#   sharing_enabled: false
#
# connections:
#   - name: warehouse_prod
#     alias: wh_prod
#     require_group: support
#     enabled: true
`

const infraGitignore = `# Meadow local files.
# Keep meadow.config.yaml in git; never commit credentials or tokens.
meadow.config.local.yaml
.meadow/
`

func infra(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: meadow infra init|import|plan|apply")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "init":
		return infraInit(rest)
	case "import":
		return infraImport(rest)
	case "plan":
		return infraPlan(rest)
	case "apply":
		return infraApply(rest)
	}
	return fmt.Errorf("unknown infra subcommand %q\n\nusage: meadow infra init|import|plan|apply", sub)
}

func infraInit(args []string) error {
	f := flag.NewFlagSet("infra init", flag.ExitOnError)
	dir := f.String("dir", ".", "target directory")
	force := f.Bool("force", false, "overwrite existing files")
	parse(f, args)

	yamlPath := filepath.Join(*dir, "meadow.config.yaml")
	gitignorePath := filepath.Join(*dir, ".gitignore")
	if !*force {
		if _, err := os.Stat(yamlPath); err == nil {
			return fmt.Errorf("%s already exists; pass --force to overwrite", yamlPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(yamlPath, []byte(infraStarterYAML), 0o644); err != nil {
		return err
	}
	fmt.Println("  created", yamlPath)
	// Never clobber an existing .gitignore: append only the lines that are
	// missing, so a real repo keeps its own rules.
	added, err := appendMissingLines(gitignorePath, infraGitignore)
	if err != nil {
		return err
	}
	switch {
	case added == 0:
		if _, err := os.Stat(gitignorePath); err == nil {
			fmt.Println("  kept", gitignorePath)
		}
	default:
		fmt.Println("  updated", gitignorePath)
	}
	return nil
}

// appendMissingLines adds the lines of block that are absent from path, creating
// the file when needed. It returns how many lines it added.
func appendMissingLines(path, block string) (int, error) {
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	have := map[string]bool{}
	for _, line := range strings.Split(string(existing), "\n") {
		have[line] = true
	}
	var missing []string
	for _, line := range strings.Split(block, "\n") {
		if line == "" || have[line] {
			continue
		}
		missing = append(missing, line)
	}
	if len(missing) == 0 {
		return 0, nil
	}
	var b strings.Builder
	b.Write(existing)
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		b.WriteString("\n")
	}
	if len(existing) > 0 {
		b.WriteString("\n")
	}
	b.WriteString(strings.Join(missing, "\n"))
	b.WriteString("\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return 0, err
	}
	return len(missing), nil
}

func infraImport(args []string) error {
	f := flag.NewFlagSet("infra import", flag.ExitOnError)
	out := f.String("o", "meadow.config.yaml", "output file (- for stdout)")
	wsFlag := f.String("workspace", "", "workspace slug")
	instance := f.Bool("instance", false, "export instance branding")
	parse(f, args)

	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w := ""
	if !*instance {
		if w, err = workspaceOr(cfg, *wsFlag); err != nil {
			return err
		}
	}
	yamlText, warnings, err := c.ExportConfig(w, *instance)
	if err != nil {
		return err
	}
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	if *out == "-" {
		fmt.Print(yamlText)
		if yamlText != "" && !strings.HasSuffix(yamlText, "\n") {
			fmt.Println()
		}
		return nil
	}
	if err := os.WriteFile(*out, []byte(yamlText), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "wrote", *out)
	return nil
}

func readConfigFile(file string) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(file)
}

func infraWorkspace(cfg *client.Config, wsFlag string, instance bool, b []byte) (string, error) {
	if instance {
		return "", nil
	}
	if wsFlag != "" {
		return wsFlag, nil
	}
	if doc, err := configfile.Parse(b); err == nil && doc.Workspace != "" {
		return doc.Workspace, nil
	}
	return workspaceOr(cfg, "")
}

func configFileArg(pos []string, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if len(pos) > 0 {
		return pos[0]
	}
	return "meadow.config.yaml"
}

func resultChanges(res map[string]any) []map[string]any {
	changes := []map[string]any{}
	if raw, ok := res["changes"].([]any); ok {
		for _, x := range raw {
			if m, ok := x.(map[string]any); ok {
				changes = append(changes, m)
			}
		}
	}
	return changes
}

func resultWarnings(res map[string]any) []string {
	warnings := []string{}
	if raw, ok := res["warnings"].([]any); ok {
		for _, x := range raw {
			if s, ok := x.(string); ok {
				warnings = append(warnings, s)
			}
		}
	}
	return warnings
}

func printWarnings(warnings []string) {
	for _, w := range warnings {
		fmt.Println("warning:", w)
	}
}

func nonNoopCount(changes []map[string]any) int {
	n := 0
	for _, ch := range changes {
		if ch["action"] != "noop" {
			n++
		}
	}
	return n
}

func infraPlan(args []string) error {
	f := flag.NewFlagSet("infra plan", flag.ExitOnError)
	file := f.String("file", "", "configuration file (overrides positional FILE)")
	f.StringVar(file, "f", "", "configuration file (overrides positional FILE)")
	instance := f.Bool("instance", false, "plan instance branding")
	wsFlag := f.String("workspace", "", "workspace slug")
	pos := parse(f, args)
	b, err := readConfigFile(configFileArg(pos, *file))
	if err != nil {
		return err
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := infraWorkspace(cfg, *wsFlag, *instance, b)
	if err != nil {
		return err
	}
	res, err := c.ApplyConfig(w, string(b), true, *instance)
	if err != nil {
		return err
	}
	changes := resultChanges(res)
	printChanges(changes, true)
	printWarnings(resultWarnings(res))
	// Drift is reported, not an error: CI wants the diff in a comment even when
	// it differs. Only an invalid document or a failed request exits non-zero.
	if n := nonNoopCount(changes); n > 0 {
		fmt.Printf("%d change(s), %d not no-op\n", len(changes), n)
		return nil
	}
	fmt.Printf("%d change(s), no drift\n", len(changes))
	return nil
}

func infraApply(args []string) error {
	f := flag.NewFlagSet("infra apply", flag.ExitOnError)
	file := f.String("file", "", "configuration file (overrides positional FILE)")
	f.StringVar(file, "f", "", "configuration file (overrides positional FILE)")
	auto := f.Bool("auto-approve", false, "apply without prompting")
	instance := f.Bool("instance", false, "apply instance branding")
	wsFlag := f.String("workspace", "", "workspace slug")
	pos := parse(f, args)
	b, err := readConfigFile(configFileArg(pos, *file))
	if err != nil {
		return err
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := infraWorkspace(cfg, *wsFlag, *instance, b)
	if err != nil {
		return err
	}

	plan, err := c.ApplyConfig(w, string(b), true, *instance)
	if err != nil {
		return err
	}
	changes := resultChanges(plan)
	printChanges(changes, true)
	printWarnings(resultWarnings(plan))

	if !*auto {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("refusing to apply without approval: pass --auto-approve when stdin is not a terminal")
		}
		answer := strings.ToLower(prompt("Apply these changes? [y/N] "))
		if answer != "y" && answer != "yes" {
			fmt.Fprintln(os.Stderr, "cancelled; no changes applied")
			return exitError{1}
		}
	}

	res, err := c.ApplyConfig(w, string(b), false, *instance)
	if err != nil {
		return err
	}
	applied := resultChanges(res)
	printChanges(applied, false)
	printWarnings(resultWarnings(res))
	fmt.Printf("%d change(s) applied\n", len(applied))
	return nil
}
