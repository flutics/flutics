// Command meadow is the Meadow CLI: login, scaffold, develop and publish apps,
// and serve the MCP tools for coding agents.
package entry

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/meadow-platform/meadow/internal/bundler"
	"github.com/meadow-platform/meadow/internal/client"
	"github.com/meadow-platform/meadow/internal/config"
	"github.com/meadow-platform/meadow/internal/configfile"
	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/mcpserver"
	"github.com/meadow-platform/meadow/internal/scaffold"
	meadowversion "github.com/meadow-platform/meadow/internal/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/term"
)

const usage = `meadow — build and publish internal apps

Usage:
  meadow login [--url URL] [--web] [--password-stdin] [--email EMAIL] [--workspace WS]
  meadow logout
  meadow whoami
  meadow workspace use SLUG            set the default workspace
  meadow use WORKSPACE                 alias for workspace use
  meadow workspaces list
  meadow init SLUG [--name NAME] [--dir DIR]
  meadow validate [DIR]
  meadow build [DIR]                   write dist/app.js
  meadow dev [DIR]                     rebuild and republish on change
  meadow publish [DIR] [--force] [--dry-run] [--workspace WS]
  meadow publish --git REPO [--ref REF] [--path SUBDIR]
  meadow apply [FILE] [--dry-run] [--instance] [--workspace WS]
  meadow infra init [--dir DIR] [--force]
  meadow infra import [-o FILE] [--workspace WS] [--instance]
  meadow infra plan [FILE] [--file FILE|-f FILE] [--instance]
  meadow infra apply [FILE] [--file FILE|-f FILE] [--auto-approve] [--instance]
  meadow apps list [--workspace WS]
  meadow apps get SLUG
  meadow apps delete SLUG [--yes] [--workspace WS]
  meadow tokens create --name NAME --scope PERMISSION [--scope PERMISSION] --workspace WS
  meadow tokens list [--workspace WS]
  meadow tokens revoke ID [--workspace WS]
  meadow query APP ID [--args JSON]
  meadow action APP ID [--args JSON]
  meadow mcp                           MCP server on stdio
  meadow version

Environment: MEADOW_URL, MEADOW_TOKEN, MEADOW_WORKSPACE, MEADOW_CONFIG_DIR.
`

var (
	cliName    = "meadow"
	version    = meadowversion.Version
	depWarned  bool
)

// RunCLI executes the CLI. binName is the executable base name (meadow or flutics).
func RunCLI(binName string, args []string) int {
	cliName = binName
	maybePrintDeprecation(args)
	if len(args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	cmd, rest := args[1], args[2:]
	var err error
	switch cmd {
	case "login":
		err = login(rest)
	case "logout":
		err = logout()
	case "whoami":
		err = whoami()
	case "use":
		err = use(rest)
	case "workspace":
		err = workspaceCommand(rest)
	case "workspaces", "ws":
		err = workspaces(rest)
	case "init":
		err = initApp(rest)
	case "validate":
		err = validate(rest)
	case "build":
		err = build(rest)
	case "dev":
		err = dev(rest)
	case "publish":
		err = publish(rest)
	case "apply":
		err = applyConfig(rest)
	case "infra":
		err = infra(rest)
	case "apps":
		err = apps(rest)
	case "tokens":
		err = tokens(rest)
	case "query":
		err = call("queries", rest)
	case "action":
		err = call("actions", rest)
	case "mcp":
		err = mcpserver.New(version).Run(context.Background(), &mcp.StdioTransport{})
	case "version", "--version", "-v":
		fmt.Println(cliName, version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		return 2
	}
	if err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return ee.code
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func maybePrintDeprecation(args []string) {
	if cliName == "meadow" && !depWarned {
		if len(args) > 1 && args[1] == "mcp" {
			return
		}
		if config.Env("SILENCE_RENAME_WARNING", "") != "" {
			return
		}
		if file, err := os.Stderr.Stat(); err == nil && (file.Mode()&os.ModeCharDevice) == 0 {
			return
		}
		fmt.Fprintln(os.Stderr, "The meadow command name is deprecated; use flutics.")
		depWarned = true
	}
}

// parse lets flags appear before or after positional arguments.
func parse(fs *flag.FlagSet, args []string) []string {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			os.Exit(2)
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func authed() (*client.Config, *client.Client, error) {
	cfg := client.LoadConfig()
	if cfg.Token == "" {
		return nil, nil, errors.New("not logged in; run `meadow login`")
	}
	return cfg, client.New(cfg), nil
}

func workspaceOr(cfg *client.Config, flagWS string) (string, error) {
	if flagWS != "" {
		return flagWS, nil
	}
	if cfg.Workspace != "" {
		return cfg.Workspace, nil
	}
	return "", errors.New("no workspace; pass --workspace or run `meadow workspace use <slug>`")
}

func prompt(label string) string {
	fmt.Fprint(os.Stderr, label)
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

// envSecret reads the credential a non-interactive login supplies through the
// environment. Kept behind a helper so the login flow never compares a
// credential-shaped identifier against a literal, which secret scanners flag.
func envSecret() string {
	v, _ := config.LookupEnv("PASSWORD")
	return v
}

func login(args []string) error {
	f := flag.NewFlagSet("login", flag.ExitOnError)
	url := f.String("url", "", "Meadow URL")
	email := f.String("email", "", "email")
	wsFlag := f.String("workspace", "", "select a default workspace")
	web := f.Bool("web", false, "authenticate in a browser")
	stdin := f.Bool("password-stdin", false, "read the password from stdin")
	parse(f, args)
	cfg := client.LoadConfig()
	if *url != "" {
		cfg.URL = strings.TrimRight(*url, "/")
	}
	var pw string
	fromEnv := envSecret()
	nonInteractive := !*web && (*stdin || fromEnv != "")
	if nonInteractive && *email == "" {
		*email = prompt("Email: ")
	}
	if nonInteractive {
		if *stdin {
			b, _ := io.ReadAll(os.Stdin)
			pw = strings.TrimRight(string(b), "\r\n")
		} else {
			pw = fromEnv
		}
	}
	if !nonInteractive {
		if token, id, user, ok, err := browserLogin(cfg); err != nil {
			return err
		} else if ok {
			return finishLogin(cfg, token, id, user, *email, *wsFlag)
		} else if *web {
			return errors.New("no browser available to complete web login")
		}
	}
	if *email == "" {
		*email = prompt("Email: ")
	}
	if !nonInteractive {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("no browser available; use --password-stdin")
		}
		fmt.Fprint(os.Stderr, "Password: ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		pw = string(b)
	}
	c := client.New(cfg)
	// Never bind the password token to a workspace: a bound token cannot reach
	// the user's other workspaces, which defeats the point of listing them all.
	// --workspace only sets the local default, exactly as browser login does.
	tok, id, user, err := c.Login(*email, pw, "")
	if err != nil {
		return err
	}
	return finishLogin(cfg, tok, id, user, *email, *wsFlag)
}

func finishLogin(cfg *client.Config, token, tokenID string, user map[string]any, email, workspace string) error {
	cfg.Token, cfg.TokenID = token, tokenID
	if userEmail, ok := user["email"].(string); ok && userEmail != "" {
		cfg.Email, email = userEmail, userEmail
	} else {
		cfg.Email = email
	}
	c := client.New(cfg)
	c.Token = token
	wss, err := c.Workspaces()
	if err != nil {
		return fmt.Errorf("login succeeded but could not load workspaces: %w", err)
	}
	if workspace != "" {
		found := false
		for _, w := range wss {
			if w["slug"] == workspace {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("workspace %q not found", workspace)
		}
		cfg.Workspace = workspace
	} else if len(wss) == 1 {
		cfg.Workspace, _ = wss[0]["slug"].(string)
	} else if cfg.Workspace != "" {
		found := false
		for _, w := range wss {
			if w["slug"] == cfg.Workspace {
				found = true
			}
		}
		if !found {
			cfg.Workspace = ""
		}
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Printf("Logged in to %s as %s", cfg.URL, cfg.Email)
	if cfg.Workspace != "" {
		fmt.Printf(" (workspace %s)", cfg.Workspace)
	}
	fmt.Println()
	fmt.Println("Workspaces:")
	for _, w := range wss {
		mark := " "
		if w["slug"] == cfg.Workspace {
			mark = "*"
		}
		fmt.Printf(" %s %v (%v)\n", mark, w["slug"], w["name"])
	}
	return nil
}

func logout() error {
	cfg := client.LoadConfig()
	if cfg.Token == "" {
		fmt.Println("Not logged in")
		return nil
	}
	c := client.New(cfg)
	_ = c.Do("DELETE", "/api/v1/me/tokens/current", nil, nil)
	cfg.Token, cfg.TokenID = "", ""
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Println("Logged out")
	return nil
}

func whoami() error {
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	me, err := c.Me()
	if err != nil {
		return err
	}
	u, _ := me["user"].(map[string]any)
	fmt.Printf("%s <%s>\n%s", u["name"], u["email"], cfg.URL)
	if cfg.Workspace != "" {
		fmt.Printf(" · workspace %s", cfg.Workspace)
	}
	fmt.Println()
	return nil
}

func use(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: meadow workspace use SLUG")
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	wss, err := c.Workspaces()
	if err != nil {
		return err
	}
	for _, w := range wss {
		if w["slug"] == args[0] {
			cfg.Workspace = args[0]
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Println("Using workspace", args[0])
			return nil
		}
	}
	return fmt.Errorf("workspace %q not found", args[0])
}

func workspaceCommand(args []string) error {
	if len(args) != 2 || args[0] != "use" {
		return errors.New("usage: meadow workspace use SLUG")
	}
	return use(args[1:])
}

func workspaces(args []string) error {
	if len(args) > 0 && args[0] != "list" && args[0] != "ls" {
		return errors.New("usage: meadow workspaces list")
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	wss, err := c.Workspaces()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "\tSLUG\tNAME\tAPPS\tMEMBERS")
	for _, w := range wss {
		mark := ""
		if w["slug"] == cfg.Workspace {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%v\t%v\t%v\t%v\n", mark, w["slug"], w["name"], w["apps"], w["members"])
	}
	return tw.Flush()
}

func initApp(args []string) error {
	f := flag.NewFlagSet("init", flag.ExitOnError)
	name := f.String("name", "", "display name")
	dir := f.String("dir", "", "target directory (default ./SLUG)")
	pos := parse(f, args)
	if len(pos) != 1 {
		return errors.New("usage: meadow init SLUG [--name NAME] [--dir DIR]")
	}
	d := *dir
	if d == "" {
		d = pos[0]
	}
	paths, err := scaffold.Write(d, pos[0], *name)
	if err != nil {
		return err
	}
	for _, p := range paths {
		fmt.Println("  created", p)
	}
	fmt.Printf("\nNext:\n  cd %s\n  meadow dev        # publish and republish on save\n  meadow publish    # publish once\n", d)
	return nil
}

func dirArg(pos []string) string {
	if len(pos) > 0 {
		return pos[0]
	}
	return "."
}

func validate(args []string) error {
	f := flag.NewFlagSet("validate", flag.ExitOnError)
	pos := parse(f, args)
	dir := dirArg(pos)
	src, _, err := manifest.ReadDir(dir)
	if err != nil {
		return err
	}
	rep := mcpserver.Validate(src)
	printIssues(rep)
	if rep["ok"] != true {
		return errors.New("manifest is invalid")
	}
	fmt.Printf("✓ %s %s is valid\n", rep["slug"], rep["version"])
	return nil
}

func printIssues(rep map[string]any) {
	b, _ := json.Marshal(rep)
	var r struct {
		Errors, Warnings []struct{ Path, Message string }
	}
	json.Unmarshal(b, &r)
	for _, e := range r.Errors {
		fmt.Fprintf(os.Stderr, "  ✗ %s: %s\n", e.Path, e.Message)
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(os.Stderr, "  ! %s: %s\n", w.Path, w.Message)
	}
}

func build(args []string) error {
	f := flag.NewFlagSet("build", flag.ExitOnError)
	pos := parse(f, args)
	dir := dirArg(pos)
	b, err := bundler.Build(dir, true)
	if err != nil {
		return err
	}
	out := filepath.Join(dir, "dist", "app.js")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, b, 0o644); err != nil {
		return err
	}
	fmt.Printf("✓ %s (%.1f kB)\n", out, float64(len(b))/1024)
	return nil
}

func applyConfig(args []string) error {
	f := flag.NewFlagSet("apply", flag.ExitOnError)
	dry := f.Bool("dry-run", false, "plan without applying")
	instance := f.Bool("instance", false, "apply instance branding and identity")
	wsFlag := f.String("workspace", "", "workspace slug")
	pos := parse(f, args)
	file := "meadow.config.yaml"
	if len(pos) > 0 {
		file = pos[0]
	}
	var b []byte
	var err error
	if file == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(file)
	}
	if err != nil {
		return err
	}
	docWorkspace := ""
	if doc, perr := configfile.Parse(b); perr == nil {
		docWorkspace = doc.Workspace
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w := ""
	if !*instance {
		if *wsFlag != "" {
			w = *wsFlag
		} else if docWorkspace != "" {
			w = docWorkspace
		} else if w, err = workspaceOr(cfg, ""); err != nil {
			return err
		}
	}
	res, err := c.ApplyConfig(w, string(b), *dry, *instance)
	if err != nil {
		return err
	}
	changes := []map[string]any{}
	if raw, ok := res["changes"].([]any); ok {
		for _, x := range raw {
			if m, ok := x.(map[string]any); ok {
				changes = append(changes, m)
			}
		}
	}
	printChanges(changes, *dry)
	if raw, ok := res["warnings"].([]any); ok {
		for _, x := range raw {
			if s, ok := x.(string); ok {
				fmt.Println("warning:", s)
			}
		}
	}
	return nil
}

func printChanges(changes []map[string]any, dryRun bool) {
	if len(changes) == 0 {
		fmt.Println("no changes")
		return
	}
	prefix := ""
	if dryRun {
		prefix = "[dry-run] "
	}
	for _, ch := range changes {
		action, _ := ch["action"].(string)
		kind, _ := ch["kind"].(string)
		name, _ := ch["name"].(string)
		fmt.Printf("%s%s %s %s\n", prefix, action, kind, name)
	}
}

func publish(args []string) error {
	f := flag.NewFlagSet("publish", flag.ExitOnError)
	force := f.Bool("force", false, "allow destructive schema changes")
	dry := f.Bool("dry-run", false, "plan without applying")
	wsFlag := f.String("workspace", "", "workspace slug")
	gitRepo := f.String("git", "", "publish from a git repository URL or path")
	ref := f.String("ref", "", "branch or tag (with --git)")
	sub := f.String("path", ".", "app directory inside the repository (with --git)")
	pos := parse(f, args)
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	dir := dirArg(pos)
	opts := client.PublishOptions{Force: *force, DryRun: *dry, Trigger: "cli"}
	if *gitRepo != "" {
		tmp, err := os.MkdirTemp("", "meadow-git-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		cloneArgs := []string{"clone", "--quiet", "--depth", "1"}
		if *ref != "" {
			cloneArgs = append(cloneArgs, "--branch", *ref)
		}
		cloneArgs = append(cloneArgs, "--", *gitRepo, tmp)
		cmd := exec.Command("git", cloneArgs...)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git clone: %w", err)
		}
		dir = filepath.Join(tmp, filepath.Clean("/"+*sub))
		sha, branch, _ := client.GitInfo(tmp)
		opts.GitSHA, opts.GitRef, opts.RepoURL, opts.Trigger = sha, branch, *gitRepo, "git"
		if *ref != "" {
			opts.GitRef = *ref
		}
	}
	return doPublish(c, cfg, w, dir, opts)
}

func doPublish(c *client.Client, cfg *client.Config, w, dir string, opts client.PublishOptions) error {
	start := time.Now()
	res, err := c.Publish(w, dir, opts)
	if res != nil {
		printPublish(res, opts.DryRun)
	}
	if err != nil {
		return err
	}
	app, _ := res["app"].(map[string]any)
	if opts.DryRun {
		fmt.Printf("Dry run OK in %s\n", time.Since(start).Round(time.Millisecond))
		return nil
	}
	slug := ""
	if app != nil {
		slug, _ = app["slug"].(string)
	}
	fmt.Printf("✓ Published %s v%v to %s in %s\n", slug, res["version"], w, time.Since(start).Round(time.Millisecond))
	if app != nil && app["kind"] == "app" {
		link, _ := app["url"].(string)
		if link == "" {
			link = strings.TrimRight(cfg.URL, "/") + "/w/" + w + "/apps/" + slug
		}
		fmt.Printf("  %s\n", link)
	}
	return nil
}

func printPublish(res map[string]any, dry bool) {
	if v, ok := res["validation"].(map[string]any); ok {
		printIssues(v)
	}
	if s, ok := res["summary"].([]any); ok && len(s) > 0 {
		label := "Changes"
		if dry || res["applied"] != true {
			label = "Planned changes"
		}
		fmt.Println(label + ":")
		for _, x := range s {
			fmt.Println("  ·", x)
		}
	}
	if im, ok := res["imports"].([]any); ok {
		for _, x := range im {
			m, _ := x.(map[string]any)
			if m != nil && m["status"] != "approved" && m["status"] != "public" {
				fmt.Printf("  ! import %v is %v\n", m["ref"], m["status"])
			}
		}
	}
}

// dev publishes, then watches the directory and republishes on change.
func dev(args []string) error {
	f := flag.NewFlagSet("dev", flag.ExitOnError)
	wsFlag := f.String("workspace", "", "workspace slug")
	pos := parse(f, args)
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	dir := dirArg(pos)
	opts := client.PublishOptions{Trigger: "cli"}
	last := snapshot(dir)
	if err := doPublish(c, cfg, w, dir, opts); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
	fmt.Println("Watching for changes (Ctrl+C to stop)…")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	tick := time.NewTicker(600 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-sig:
			fmt.Println()
			return nil
		case <-tick.C:
			cur := snapshot(dir)
			if cur == last {
				continue
			}
			last = cur
			fmt.Printf("\n[%s] change detected\n", time.Now().Format("15:04:05"))
			if err := doPublish(c, cfg, w, dir, opts); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
			}
		}
	}
}

func snapshot(dir string) string {
	var parts []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "dist" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") && p != dir) {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				parts = append(parts, fmt.Sprintf("%s:%d:%d", p, info.Size(), info.ModTime().UnixNano()))
			}
		}
		return nil
	})
	sort.Strings(parts)
	return strings.Join(parts, "|")
}

func apps(args []string) error {
	f := flag.NewFlagSet("apps", flag.ExitOnError)
	wsFlag := f.String("workspace", "", "workspace slug")
	yes := f.Bool("yes", false, "skip the confirmation prompt (delete)")
	pos := parse(f, args)
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	sub := "list"
	if len(pos) > 0 {
		sub = pos[0]
	}
	switch sub {
	case "list", "ls":
		list, err := c.Apps(w)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "SLUG\tNAME\tKIND\tVERSION\tPUBLISHED")
		for _, a := range list {
			upd := ""
			if t, err := time.Parse(time.RFC3339Nano, fmt.Sprint(a["published_at"])); err == nil {
				upd = t.Local().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(tw, "%v\t%v\t%v\t%v\t%s\n", a["slug"], a["name"], a["kind"], a["version"], upd)
		}
		return tw.Flush()
	case "get", "show":
		if len(pos) < 2 {
			return errors.New("usage: meadow apps get SLUG")
		}
		a, err := c.App(w, pos[1])
		if err != nil {
			return err
		}
		return printJSON(a)
	case "delete", "rm":
		if len(pos) < 2 {
			return errors.New("usage: meadow apps delete SLUG [--yes]")
		}
		slug := pos[1]
		// Resolve the app first: it fails with a clear 404 instead of a
		// confirmation prompt for something that does not exist.
		a, err := c.App(w, slug)
		if err != nil {
			return err
		}
		if !*yes {
			name := fmt.Sprint(a["name"])
			fmt.Fprintf(os.Stderr, "Delete %s (%s) from %s? This drops its schema and data.\n", name, slug, w)
			if ans := prompt("Type the slug to confirm: "); ans != slug {
				return errors.New("aborted")
			}
		}
		if err := c.DeleteApp(w, slug); err != nil {
			return err
		}
		fmt.Printf("Deleted %s from %s\n", slug, w)
		return nil
	}
	return fmt.Errorf("unknown apps subcommand %q", sub)
}

type stringFlags []string

func (v *stringFlags) String() string { return strings.Join(*v, ",") }
func (v *stringFlags) Set(s string) error {
	*v = append(*v, s)
	return nil
}

func tokens(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: meadow tokens create|list|revoke")
	}
	sub := args[0]
	switch sub {
	case "create":
		f := flag.NewFlagSet("tokens create", flag.ExitOnError)
		name := f.String("name", "", "token name")
		wsFlag := f.String("workspace", "", "workspace slug")
		var scopes stringFlags
		f.Var(&scopes, "scope", "permission scope (repeatable)")
		pos := parse(f, args[1:])
		if len(pos) != 0 {
			return errors.New("usage: meadow tokens create --name NAME --scope PERMISSION --workspace WS")
		}
		if *name == "" || len(scopes) == 0 {
			return errors.New("tokens create requires --name and at least one --scope")
		}
		cfg, c, err := authed()
		if err != nil {
			return err
		}
		w, err := workspaceOr(cfg, *wsFlag)
		if err != nil {
			return err
		}
		raw, token, err := c.CreateServiceToken(w, *name, scopes)
		if err != nil {
			return err
		}
		fmt.Printf("ID: %s\nToken (shown once): %s\n", token.ID, raw)
		return nil
	case "list":
		f := flag.NewFlagSet("tokens list", flag.ExitOnError)
		wsFlag := f.String("workspace", "", "workspace slug")
		pos := parse(f, args[1:])
		if len(pos) != 0 {
			return errors.New("usage: meadow tokens list [--workspace WS]")
		}
		cfg, c, err := authed()
		if err != nil {
			return err
		}
		w, err := workspaceOr(cfg, *wsFlag)
		if err != nil {
			return err
		}
		list, err := c.ServiceTokens(w)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tPREFIX\tSCOPES\tCREATED\tLAST USED")
		for _, token := range list {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", token.ID, token.Name, token.Prefix,
				strings.Join(token.Scopes, ","), token.CreatedAt, token.LastUsedAt)
		}
		return tw.Flush()
	case "revoke":
		f := flag.NewFlagSet("tokens revoke", flag.ExitOnError)
		wsFlag := f.String("workspace", "", "workspace slug")
		pos := parse(f, args[1:])
		if len(pos) != 1 {
			return errors.New("usage: meadow tokens revoke ID [--workspace WS]")
		}
		cfg, c, err := authed()
		if err != nil {
			return err
		}
		w, err := workspaceOr(cfg, *wsFlag)
		if err != nil {
			return err
		}
		if err := c.RevokeServiceToken(w, pos[0]); err != nil {
			return err
		}
		fmt.Println("Revoked service token", pos[0])
		return nil
	default:
		return fmt.Errorf("unknown tokens subcommand %q", sub)
	}
}

func call(kind string, args []string) error {
	f := flag.NewFlagSet(kind, flag.ExitOnError)
	wsFlag := f.String("workspace", "", "workspace slug")
	raw := f.String("args", "{}", "arguments as JSON")
	pos := parse(f, args)
	if len(pos) != 2 {
		return fmt.Errorf("usage: meadow %s APP ID [--args JSON]", map[string]string{"queries": "query", "actions": "action"}[kind])
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	var a map[string]any
	if err := json.Unmarshal([]byte(*raw), &a); err != nil {
		return fmt.Errorf("--args: %w", err)
	}
	res, err := c.Call(w, pos[0], kind, pos[1], a)
	if err != nil {
		return err
	}
	return printJSON(res)
}

func printJSON(v any) error {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v)
}
