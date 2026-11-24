package core

import (
	"context"
	"sort"
	"strings"

	"github.com/meadow-platform/meadow/internal/configfile"
)

// ExportedConfig is a meadow/v1 document plus the values that could not be
// round-tripped safely.
type ExportedConfig struct {
	Document *configfile.Document
	Warnings []string
}

func sortLower(in []string) {
	sort.Slice(in, func(i, j int) bool {
		a, b := strings.ToLower(in[i]), strings.ToLower(in[j])
		if a == b {
			return in[i] < in[j]
		}
		return a < b
	})
}

// ExportWorkspaceConfig serializes the editable state of a workspace as a
// meadow/v1 document. Built-in roles are omitted because they cannot be edited;
// secret VALUES, credentials and tokens are never included — declared secrets
// export their name and metadata only. The result applies back as an all-noop.
func (s *Service) ExportWorkspaceConfig(ctx context.Context, wsID, wsSlug string) (*ExportedConfig, error) {
	// TODO(2.0): emit apiVersion: flutics/v1
	doc := &configfile.Document{APIVersion: "meadow/v1", Workspace: wsSlug}
	out := &ExportedConfig{Document: doc}

	roles, err := s.ListRoles(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		if r.Builtin {
			continue
		}
		perms := append([]string(nil), r.Permissions...)
		sortLower(perms)
		doc.Roles = append(doc.Roles, configfile.Role{
			Name:        r.Name,
			Description: r.Description,
			Permissions: perms,
		})
	}
	sort.Slice(doc.Roles, func(i, j int) bool {
		return strings.ToLower(doc.Roles[i].Name) < strings.ToLower(doc.Roles[j].Name)
	})

	groups, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		roleNames := make([]string, 0, len(g.Roles))
		for _, r := range g.Roles {
			roleNames = append(roleNames, r.Name)
		}
		sortLower(roleNames)

		emails := make([]string, 0, len(g.Members))
		seen := map[string]bool{}
		for _, m := range g.Members {
			u, err := s.GetUser(ctx, m.ID)
			if err != nil {
				return nil, err
			}
			email := strings.ToLower(strings.TrimSpace(u.Email))
			if email == "" || seen[email] {
				continue
			}
			seen[email] = true
			emails = append(emails, email)
		}
		sort.Strings(emails)

		group := configfile.Group{
			Name:        g.Name,
			Description: g.Description,
			Roles:       roleNames,
			Members:     emails,
		}
		if g.Source == "scim" {
			group.Source = g.Source
			if g.ExternalID != nil {
				group.ExternalID = *g.ExternalID
			}
			// Membership belongs to the identity provider, not to this file.
			// Emitting the member list would invite a hand edit that apply must
			// then reject, and would write every synced user's email into a
			// config file that is committed to git. An absent members key leaves
			// the stored membership untouched (MembersSet stays false).
			group.Members = nil
		}
		doc.Groups = append(doc.Groups, group)
	}
	sort.Slice(doc.Groups, func(i, j int) bool {
		return strings.ToLower(doc.Groups[i].Name) < strings.ToLower(doc.Groups[j].Name)
	})

	agent, err := s.GetAgentSettings(ctx, wsID)
	if err != nil {
		return nil, err
	}
	sharing := s.SharingEnabled(ctx, wsID)
	enabled, writes := agent.Enabled, agent.Writes
	confirm, budget := agent.ConfirmDestructive, agent.BudgetPerHour
	doc.Settings = &configfile.Settings{
		Agent: &configfile.AgentSettings{
			Enabled:            &enabled,
			Writes:             &writes,
			ConfirmDestructive: &confirm,
			BudgetPerHour:      &budget,
		},
		SharingEnabled: &sharing,
	}

	enabledConns, err := s.enabledConnectionNames(ctx, wsID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(enabledConns))
	for key := range enabledConns {
		names = append(names, key)
	}
	sort.Strings(names)
	for _, key := range names {
		c := enabledConns[key]
		allowed := append([]string(nil), c.AllowedRoles...)
		sortLower(allowed)
		on := true
		doc.Connections = append(doc.Connections, configfile.Connection{
			Name:         c.Name,
			Alias:        c.Alias,
			RequireGroup: c.RequireGroup,
			AllowedRoles: allowed,
			Enabled:      &on,
		})
	}
	if len(doc.Connections) > 0 {
		out.Warnings = append(out.Warnings,
			"connections are exported as enablement only; definitions and credentials stay in Settings → Connections")
	}

	secretList, err := s.ListWorkspaceSecrets(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, sc := range secretList {
		exported := configfile.Secret{Name: sc.Name, Kind: sc.Kind, Description: sc.Description}
		if sc.AppsMayUse {
			apps := true
			exported.AppsMayUse = &apps
		}
		doc.Secrets = append(doc.Secrets, exported)
	}
	sort.Slice(doc.Secrets, func(i, j int) bool { return doc.Secrets[i].Name < doc.Secrets[j].Name })
	if len(doc.Secrets) > 0 {
		out.Warnings = append(out.Warnings,
			"secret values are never exported; add value.from_env to each exported secret to reconcile its value on apply, otherwise the stored value is left alone")
	}
	return out, nil
}

// ExportInstanceConfig serializes the instance settings that are safe to keep
// in git: branding, the identity provider and its group rules. Secrets are
// exported by name, never by value.
func (s *Service) ExportInstanceConfig(ctx context.Context) (*ExportedConfig, error) {
	b, err := s.GetInstanceBranding(ctx)
	if err != nil {
		return nil, err
	}
	br := &configfile.Branding{}
	if v := strings.TrimSpace(b.CompanyName); v != "" {
		br.CompanyName = &v
	}
	if v := strings.TrimSpace(b.PrimaryColor); v != "" {
		br.PrimaryColor = &v
	}
	if v := strings.TrimSpace(b.PrimaryColorDark); v != "" {
		br.PrimaryColorDark = &v
	}
	// TODO(2.0): emit apiVersion: flutics/v1
	doc := &configfile.Document{APIVersion: "meadow/v1", Branding: br}
	warnings := s.ExportInstanceIdentity(ctx, doc)
	return &ExportedConfig{Document: doc, Warnings: warnings}, nil
}
