package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"

	"os"
)

func users(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: flutics users list|invite")
	}
	switch args[0] {
	case "list", "ls":
		return usersList(args[1:])
	case "invite":
		return usersInvite(args[1:])
	default:
		return fmt.Errorf("unknown users subcommand %q", args[0])
	}
}

func usersList(args []string) error {
	f := flag.NewFlagSet("users list", flag.ExitOnError)
	wsFlag := f.String("workspace", "", "workspace slug")
	parse(f, args)
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	list, err := c.WorkspaceUsers(w)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tNAME\tSTATUS\tSOURCE")
	for _, u := range list {
		fmt.Fprintf(tw, "%v\t%v\t%v\t%v\n", u["email"], u["name"], u["status"], u["source"])
	}
	return tw.Flush()
}

func usersInvite(args []string) error {
	f := flag.NewFlagSet("users invite", flag.ExitOnError)
	wsFlag := f.String("workspace", "", "workspace slug")
	name := f.String("name", "", "display name")
	roleName := f.String("role", "", "role name (default Member)")
	pos := parse(f, args)
	if len(pos) != 1 {
		return errors.New("usage: flutics users invite EMAIL [--name NAME] [--role ROLE]")
	}
	email := strings.TrimSpace(pos[0])
	if !strings.Contains(email, "@") {
		return errors.New("a valid email is required")
	}
	cfg, c, err := authed()
	if err != nil {
		return err
	}
	w, err := workspaceOr(cfg, *wsFlag)
	if err != nil {
		return err
	}
	roleID := ""
	if rn := strings.TrimSpace(*roleName); rn != "" {
		roles, err := c.WorkspaceRoles(w)
		if err != nil {
			return err
		}
		for _, r := range roles {
			if strings.EqualFold(fmt.Sprint(r["name"]), rn) {
				roleID, _ = r["id"].(string)
				break
			}
		}
		if roleID == "" {
			return fmt.Errorf("role %q not found in workspace %s", rn, w)
		}
	}
	out, err := c.InviteUser(w, email, strings.TrimSpace(*name), roleID)
	if err != nil {
		return err
	}
	fmt.Printf("Invited %s\n", email)
	for _, w := range warningsFromJSON(out) {
		fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
	}
	if link, _ := out["enrollment_url"].(string); link != "" {
		fmt.Printf("Enrollment link: %s\n", link)
	}
	return nil
}

func warningsFromJSON(res map[string]any) []string {
	var out []string
	if raw, ok := res["warnings"].([]any); ok {
		for _, x := range raw {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}
