package core

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/flutics/flutics/internal/configfile"
	"github.com/flutics/flutics/internal/vault"
)

// Change is one reconciled config item.
type Change struct {
	Kind   string `json:"kind"`   // role | group | settings | connection
	Action string `json:"action"` // create | update | noop | enable | disable
	Name   string `json:"name"`
	Detail string `json:"detail"`
}

// ApplyResult is the plan (and, unless dry-run, the outcome) of an apply.
type ApplyResult struct {
	OK       bool     `json:"ok"`
	DryRun   bool     `json:"dry_run"`
	Changes  []Change `json:"changes"`
	Warnings []string `json:"warnings,omitempty"`
}

type rolePlan struct {
	action      string
	id          string
	name        string
	description string
	permissions []string
	change      Change
}

type groupPlan struct {
	action        string
	id            string
	name          string
	description   string
	memberIDs     []string
	memberEmails  []string
	roleNames     []string
	nameChanged   bool
	descChanged   bool
	membersChange bool
	rolesChange   bool
	change        Change
}

type settingsPlan struct {
	agentChanged   bool
	agent          AgentSettings
	sharingChanged bool
	sharing        bool
	changes        []Change
}

type connectionPlan struct {
	action       string
	id           string
	name         string
	alias        string
	requireGroup string
	allowedRoles []string
	change       Change
	warning      string
}

type workspaceConfigPlan struct {
	roles       []*rolePlan
	groups      []*groupPlan
	warnings    []string
	settings    *settingsPlan
	connections []*connectionPlan
	secrets     []*secretPlan
}

// secretPlan reconciles one declared secret. value is set only when the stored
// secret must change; a nil value means metadata-only (or nothing at all).
type secretPlan struct {
	action      string
	name        string
	kind        string
	description string
	appsMayUse  *bool
	value       []byte
	change      Change
}

// sameSecretValue compares two secret values without keeping either in the plan
// output or the audit log. Hashing first makes the comparison non-reversible and
// fixed-time regardless of length.
func sameSecretValue(a, b []byte) bool {
	ah, bh := sha256.Sum256(a), sha256.Sum256(b)
	return subtle.ConstantTimeCompare(ah[:], bh[:]) == 1
}

// Never accepted, whoever sends the value: a config file has no reason to name them.
var forbiddenConfigEnvVars = []string{"DATABASE_URL", "FLUTICS_SECRET", "FLUTICS_CELL_MASTER_KEY"}

// lookupConfigEnv reads the value for a config file's from_env field. A value
// sent with the apply request wins; otherwise self-hosted installs read the
// server environment when the name is allowlisted; hosted cells read none.
func (s *Service) lookupConfigEnv(doc *configfile.Document, name string) (string, error) {
	if slices.Contains(forbiddenConfigEnvVars, name) {
		return "", errf(422, "environment variable %s cannot be referenced from config files", name)
	}
	if doc != nil && doc.ApplyEnv[name] != "" {
		return doc.ApplyEnv[name], nil
	}
	if s.Cfg.Cell.Mode {
		return "", errf(422, "environment variable %s is not set where you run the Flutics CLI; hosted workspaces never read server variables, so export it there or set the secret in Settings", name)
	}
	if !slices.Contains(s.Cfg.ConfigEnvAllowlist, name) {
		return "", errf(422, "environment variable %s is not allowed in config files; export it where you run the Flutics CLI, or allow it with FLUTICS_CONFIG_ENV_ALLOWLIST on the server", name)
	}
	return os.Getenv(name), nil
}

// planSecrets reconciles the declared secrets against the vault. The value is
// read from the environment named by the document and compared by hash with the
// stored value; neither value ever reaches the plan, the output or the audit log.
// An unset or empty variable is not an error and never clears a stored secret.
func (s *Service) planSecrets(ctx context.Context, wsID string, doc *configfile.Document) ([]*secretPlan, []string, error) {
	if doc == nil || len(doc.Secrets) == 0 {
		return nil, nil, nil
	}
	in := doc.Secrets
	if s.Vault == nil {
		return nil, nil, errf(500, "vault not configured")
	}
	scope := vault.Scope{Kind: "workspace", WorkspaceID: wsID}
	desired := append([]configfile.Secret(nil), in...)
	sort.Slice(desired, func(i, j int) bool { return desired[i].Name < desired[j].Name })

	var plans []*secretPlan
	var warnings []string
	for _, sc := range desired {
		sp := &secretPlan{name: sc.Name, kind: sc.Kind, description: sc.Description, appsMayUse: sc.AppsMayUse}
		cur, meta, err := s.Vault.Get(ctx, scope, sc.Name)
		if err != nil && !errors.Is(err, vault.ErrNotFound) {
			return nil, nil, err
		}
		exists := err == nil

		var incoming []byte
		envName := ""
		if sc.Value != nil {
			envName = sc.Value.FromEnv
			raw, err := s.lookupConfigEnv(doc, envName)
			if err != nil {
				return nil, nil, err
			}
			if raw != "" {
				incoming = []byte(raw)
			}
		}

		if !exists && incoming == nil {
			// Nothing stored and nothing to store: report it rather than failing,
			// so a CI run without the secret exported still applies everything else.
			// A document may name no source at all (an export does), so say that
			// instead of naming an empty variable.
			if envName == "" {
				warnings = append(warnings, fmt.Sprintf(
					"secret %s does not exist and the document declares no value source; skipped", sc.Name))
			} else {
				warnings = append(warnings, fmt.Sprintf(
					"secret %s does not exist and %s is not set; skipped", sc.Name, envName))
			}
			continue
		}

		metaChanged := exists && ((sc.Kind != "" && sc.Kind != meta.Kind) ||
			(sc.Description != "" && sc.Description != meta.Description) ||
			(sc.AppsMayUse != nil && *sc.AppsMayUse != meta.AppsMayUse))

		switch {
		case !exists:
			sp.action = "create"
			sp.value = incoming
			sp.change = Change{Kind: "secret", Action: "create", Name: sc.Name, Detail: "value from $" + envName}
		case incoming != nil && !sameSecretValue(cur, incoming):
			sp.action = "update"
			sp.value = incoming
			sp.change = Change{Kind: "secret", Action: "update", Name: sc.Name, Detail: "value from $" + envName + " (changed)"}
		case metaChanged:
			sp.action = "update"
			sp.change = Change{Kind: "secret", Action: "update", Name: sc.Name, Detail: "metadata only"}
		default:
			sp.action = "noop"
			sp.change = Change{Kind: "secret", Action: "noop", Name: sc.Name}
		}
		plans = append(plans, sp)
	}
	return plans, warnings, nil
}

func sameStringSet(a, b []string) bool {
	as := map[string]bool{}
	for _, x := range a {
		as[strings.ToLower(strings.TrimSpace(x))] = true
	}
	bs := map[string]bool{}
	for _, x := range b {
		bs[strings.ToLower(strings.TrimSpace(x))] = true
	}
	if len(as) != len(bs) {
		return false
	}
	for x := range as {
		if !bs[x] {
			return false
		}
	}
	return true
}

func setDiff(a, b []string) (added, removed []string) {
	as := map[string]bool{}
	for _, x := range a {
		as[strings.ToLower(strings.TrimSpace(x))] = true
	}
	bs := map[string]bool{}
	for _, x := range b {
		bs[strings.ToLower(strings.TrimSpace(x))] = true
	}
	for x := range bs {
		if !as[x] {
			added = append(added, x)
		}
	}
	for x := range as {
		if !bs[x] {
			removed = append(removed, x)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// ApplyWorkspaceConfig validates references, computes the change list and
// (unless dryRun) executes it. Validation errors are returned before any write;
// a database error during execution can leave earlier changes committed, so the
// failure is recorded in the audit log instead of being reported as a clean
// no-op.
func (s *Service) ApplyWorkspaceConfig(ctx context.Context, wsID, actorID string, doc *configfile.Document, dryRun bool) (res *ApplyResult, err error) {
	var planned int
	var writing bool
	defer func() {
		// A database error mid-execution leaves earlier changes committed. Record
		// that loudly instead of letting the caller assume a clean rollback. res is
		// nil on these paths, so the count comes from the plan snapshot.
		if err != nil && writing {
			s.Audit(ctx, wsID, actorID, "", "config.apply.failed", wsID, map[string]any{"planned": planned, "error": err.Error()})
		}
	}()
	plan, err := s.planWorkspaceConfig(ctx, wsID, doc, dryRun)
	if err != nil {
		return nil, err
	}
	res = &ApplyResult{OK: true, DryRun: dryRun, Changes: []Change{}}
	res.Warnings = append(res.Warnings, plan.warnings...)
	for _, r := range plan.roles {
		res.Changes = append(res.Changes, r.change)
	}
	for _, g := range plan.groups {
		res.Changes = append(res.Changes, g.change)
	}
	if plan.settings != nil {
		res.Changes = append(res.Changes, plan.settings.changes...)
	}
	for _, c := range plan.connections {
		res.Changes = append(res.Changes, c.change)
		if c.warning != "" {
			res.Warnings = append(res.Warnings, c.warning)
		}
	}
	for _, sp := range plan.secrets {
		res.Changes = append(res.Changes, sp.change)
	}
	if dryRun {
		return res, nil
	}
	planned = len(res.Changes)

	roleIDs := map[string]string{}
	roles, err := s.ListRoles(ctx, wsID)
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		roleIDs[strings.ToLower(r.Name)] = r.ID
	}
	// Set only immediately before the first write, so a pure read failure is not
	// recorded as a committed partial apply.
	writing = true
	for _, rp := range plan.roles {
		switch rp.action {
		case "create":
			id, err := s.CreateRole(ctx, wsID, rp.name, rp.description, rp.permissions)
			if err != nil {
				return nil, err
			}
			roleIDs[strings.ToLower(rp.name)] = id
		}
	}

	for _, gp := range plan.groups {
		if gp.action == "create" {
			g, err := s.CreateGroup(ctx, wsID, gp.name, gp.description, "local", nil)
			if err != nil {
				return nil, err
			}
			gp.id = g.ID
			if len(gp.memberIDs) > 0 {
				if err := s.SetGroupMembers(ctx, wsID, gp.id, gp.memberIDs); err != nil {
					return nil, err
				}
			}
			if len(gp.roleNames) > 0 {
				ids, err := resolveRoleIDs(roleIDs, gp.roleNames)
				if err != nil {
					return nil, err
				}
				if err := s.SetSubjectRoles(ctx, wsID, "group", gp.id, ids); err != nil {
					return nil, err
				}
			}
			continue
		}
		if gp.action != "update" {
			continue
		}
		if gp.nameChanged {
			name := gp.name
			if err := s.UpdateGroup(ctx, wsID, gp.id, &name, nil); err != nil {
				return nil, err
			}
		}
		if gp.descChanged {
			desc := gp.description
			if err := s.UpdateGroup(ctx, wsID, gp.id, nil, &desc); err != nil {
				return nil, err
			}
		}
		if gp.membersChange {
			if err := s.SetGroupMembers(ctx, wsID, gp.id, gp.memberIDs); err != nil {
				return nil, err
			}
		}
		if gp.rolesChange {
			ids, err := resolveRoleIDs(roleIDs, gp.roleNames)
			if err != nil {
				return nil, err
			}
			if err := s.SetSubjectRoles(ctx, wsID, "group", gp.id, ids); err != nil {
				return nil, err
			}
		}
	}

	if plan.settings != nil {
		if plan.settings.agentChanged {
			if err := s.SetAgentSettings(ctx, wsID, plan.settings.agent); err != nil {
				return nil, err
			}
		}
		if plan.settings.sharingChanged {
			if err := s.SetSharingEnabled(ctx, wsID, plan.settings.sharing); err != nil {
				return nil, err
			}
		}
	}

	for _, cp := range plan.connections {
		switch cp.action {
		case "enable", "update":
			if err := s.EnableWorkspaceConnection(ctx, wsID, actorID, cp.id, cp.alias, cp.requireGroup, cp.allowedRoles); err != nil {
				return nil, err
			}
		case "disable":
			if err := s.DisableWorkspaceConnection(ctx, wsID, cp.id, actorID); err != nil {
				return nil, err
			}
		}
	}

	for _, sp := range plan.secrets {
		if sp.action != "create" && sp.action != "update" {
			continue
		}
		if sp.value == nil {
			// Metadata only. Patch rather than Put: Put defaults an empty kind to
			// "generic", which would silently downgrade a stored password or
			// private_key. Patching also leaves value and version untouched, so a
			// CI run without the variable exported cannot clobber a live secret.
			patch := SecretPatchInput{AppsMayUse: sp.appsMayUse}
			if sp.kind != "" {
				kind := sp.kind
				patch.Kind = &kind
			}
			if sp.description != "" {
				desc := sp.description
				patch.Description = &desc
			}
			if _, err := s.PatchWorkspaceSecret(ctx, wsID, sp.name, patch, actorID, false); err != nil {
				return nil, err
			}
			continue
		}
		if _, err := s.PutWorkspaceSecret(ctx, wsID, sp.name, SecretPutInput{
			Kind: sp.kind, Description: sp.description, AppsMayUse: sp.appsMayUse, Value: sp.value,
		}, actorID); err != nil {
			return nil, err
		}
	}

	s.Audit(ctx, wsID, actorID, "", "config.apply", wsID, map[string]any{"changes": len(res.Changes), "dry_run": dryRun})
	return res, nil
}

func resolveRoleIDs(byName map[string]string, names []string) ([]string, error) {
	ids := make([]string, 0, len(names))
	for _, n := range names {
		id := byName[strings.ToLower(n)]
		if id == "" {
			return nil, errf(422, "unknown role %q", n)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// UnchangedGroups names the file's groups that apply would leave as they are.
// It returns none when the file cannot be planned, so callers stay strict.
func (s *Service) UnchangedGroups(ctx context.Context, wsID string, doc *configfile.Document) map[string]bool {
	plan, err := s.planWorkspaceConfig(ctx, wsID, &configfile.Document{Roles: doc.Roles, Groups: doc.Groups}, true)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for _, g := range plan.groups {
		if g.action == "noop" {
			out[g.name] = true
		}
	}
	return out
}

func (s *Service) planWorkspaceConfig(ctx context.Context, wsID string, doc *configfile.Document, dryRun bool) (*workspaceConfigPlan, error) {
	plan := &workspaceConfigPlan{}

	roles, err := s.ListRoles(ctx, wsID)
	if err != nil {
		return nil, err
	}
	roleByName := map[string]*Role{}
	for _, r := range roles {
		roleByName[strings.ToLower(r.Name)] = r
	}
	fileRoles := map[string]bool{}
	for _, r := range doc.Roles {
		fileRoles[strings.ToLower(r.Name)] = true
	}

	desiredRoles := append([]configfile.Role(nil), doc.Roles...)
	sort.Slice(desiredRoles, func(i, j int) bool {
		return strings.ToLower(desiredRoles[i].Name) < strings.ToLower(desiredRoles[j].Name)
	})
	for _, r := range desiredRoles {
		existing := roleByName[strings.ToLower(r.Name)]
		rp := &rolePlan{name: r.Name, description: r.Description, permissions: r.Permissions}
		switch {
		case existing != nil && existing.Builtin:
			if r.PermissionsSet && !sameStringSet(existing.Permissions, r.Permissions) {
				return nil, errf(422, "built-in role %s cannot be modified", existing.Name)
			}
			rp.action = "noop"
			rp.id = existing.ID
			rp.change = Change{Kind: "role", Action: "noop", Name: r.Name, Detail: "built-in role"}
		case existing == nil:
			rp.action = "create"
			rp.change = Change{Kind: "role", Action: "create", Name: r.Name, Detail: "permissions: " + permList(r.Permissions)}
		default:
			rp.id = existing.ID
			if !strings.EqualFold(existing.Name, r.Name) || (r.DescriptionSet && existing.Description != r.Description) ||
				(r.PermissionsSet && !sameStringSet(existing.Permissions, r.Permissions)) {
				// Custom roles are org-wide (migration 0061); a workspace apply must not
				// change them, and failing here keeps the apply from writing anything.
				return nil, errf(422, "role %s is org-wide and cannot be changed by a workspace config; use /api/v1/org/roles", existing.Name)
			}
			rp.action = "noop"
			rp.change = Change{Kind: "role", Action: "noop", Name: r.Name}
		}
		plan.roles = append(plan.roles, rp)
	}

	for _, g := range doc.Groups {
		for _, r := range g.Roles {
			if !fileRoles[strings.ToLower(r)] && roleByName[strings.ToLower(r)] == nil {
				return nil, errf(422, "unknown role %q", r)
			}
		}
	}

	groups, err := s.ListGroups(ctx, wsID)
	if err != nil {
		return nil, err
	}
	groupBySlug := map[string]*Group{}
	groupByLowerName := map[string]*Group{}
	for _, g := range groups {
		groupBySlug[g.Slug] = g
		groupByLowerName[strings.ToLower(g.Name)] = g
	}
	desiredGroups := append([]configfile.Group(nil), doc.Groups...)
	sort.Slice(desiredGroups, func(i, j int) bool {
		return strings.ToLower(desiredGroups[i].Name) < strings.ToLower(desiredGroups[j].Name)
	})
	seenGroups := map[string]bool{}
	for _, g := range desiredGroups {
		memberEmails := uniqueSortedEmails(g.Members)
		existing := groupByLowerName[strings.ToLower(g.Name)]
		if existing == nil {
			existing = groupBySlug[Slugify(g.Name)]
		}
		if existing != nil && seenGroups[existing.ID] {
			return nil, errf(409, "group %q conflicts with another group in the file", g.Name)
		}
		if existing != nil {
			seenGroups[existing.ID] = true
		}
		existingEmails := []string{}
		if existing != nil {
			for _, m := range existing.Members {
				if u, err := s.GetUser(ctx, m.ID); err == nil {
					existingEmails = append(existingEmails, strings.ToLower(u.Email))
				}
			}
		}
		renamed := existing != nil && existing.Name != g.Name
		membersChange := existing != nil && g.MembersSet && !sameStringSet(existingEmails, memberEmails)
		if existing != nil && existing.Source == "scim" && (renamed || membersChange) {
			message := fmt.Sprintf("group %s is managed by SCIM and its members cannot be changed", existing.Name)
			if renamed {
				message = fmt.Sprintf("group %s is managed by SCIM and cannot be renamed", existing.Name)
			}
			if !dryRun {
				return nil, errf(422, "%s", message)
			}
			plan.groups = append(plan.groups, &groupPlan{
				action: "blocked",
				name:   g.Name,
				change: Change{Kind: "group", Action: "blocked", Name: g.Name, Detail: message},
			})
			plan.warnings = append(plan.warnings, message)
			continue
		}
		memberIDs := []string{}
		for _, email := range memberEmails {
			u, err := s.FindUserByEmail(ctx, email)
			if err != nil || u == nil || !s.IsMember(ctx, wsID, u.ID) {
				return nil, errf(422, "user %s is not a member of this workspace", email)
			}
			memberIDs = append(memberIDs, u.ID)
		}
		sort.Strings(memberEmails)
		roleNames := append([]string(nil), g.Roles...)
		sort.Slice(roleNames, func(i, j int) bool { return strings.ToLower(roleNames[i]) < strings.ToLower(roleNames[j]) })

		gp := &groupPlan{name: g.Name, description: g.Description, memberIDs: memberIDs, memberEmails: memberEmails, roleNames: roleNames}
		if existing == nil {
			gp.action = "create"
			gp.change = Change{Kind: "group", Action: "create", Name: g.Name, Detail: fmt.Sprintf("members: %d, roles: %s", len(memberEmails), nameList(roleNames))}
			plan.groups = append(plan.groups, gp)
			continue
		}
		gp.id = existing.ID
		existingRoles := make([]string, 0, len(existing.Roles))
		for _, r := range existing.Roles {
			existingRoles = append(existingRoles, r.Name)
		}
		gp.nameChanged = renamed
		gp.descChanged = g.DescriptionSet && existing.Description != g.Description
		gp.membersChange = membersChange
		gp.rolesChange = g.RolesSet && !sameStringSet(existingRoles, roleNames)
		if gp.nameChanged || gp.descChanged || gp.membersChange || gp.rolesChange {
			gp.action = "update"
			gp.change = Change{Kind: "group", Action: "update", Name: g.Name, Detail: groupDetail(existing, gp, existingEmails)}
		} else {
			gp.action = "noop"
			gp.change = Change{Kind: "group", Action: "noop", Name: g.Name}
		}
		plan.groups = append(plan.groups, gp)
	}

	if doc.Settings != nil {
		sp, err := s.planSettings(ctx, wsID, doc.Settings)
		if err != nil {
			return nil, err
		}
		plan.settings = sp
	}

	connections, err := s.planConnections(ctx, wsID, doc.Connections)
	if err != nil {
		return nil, err
	}
	plan.connections = connections

	secrets, secretWarnings, err := s.planSecrets(ctx, wsID, doc)
	if err != nil {
		return nil, err
	}
	plan.secrets = secrets
	plan.warnings = append(plan.warnings, secretWarnings...)
	return plan, nil
}

func uniqueSortedEmails(raw []string) []string {
	seen := map[string]bool{}
	emails := make([]string, 0, len(raw))
	for _, value := range raw {
		email := strings.ToLower(strings.TrimSpace(value))
		if email == "" || seen[email] {
			continue
		}
		seen[email] = true
		emails = append(emails, email)
	}
	sort.Strings(emails)
	return emails
}

func (s *Service) planSettings(ctx context.Context, wsID string, in *configfile.Settings) (*settingsPlan, error) {
	cur, err := s.GetAgentSettings(ctx, wsID)
	if err != nil {
		return nil, err
	}
	sp := &settingsPlan{agent: cur}
	if in.Agent != nil {
		if in.Agent.Enabled != nil && *in.Agent.Enabled != cur.Enabled {
			sp.agent.Enabled = *in.Agent.Enabled
			sp.changes = append(sp.changes, boolChange("agent.enabled", cur.Enabled, *in.Agent.Enabled))
			sp.agentChanged = true
		}
		if in.Agent.Writes != nil && *in.Agent.Writes != cur.Writes {
			sp.agent.Writes = *in.Agent.Writes
			sp.changes = append(sp.changes, boolChange("agent.writes", cur.Writes, *in.Agent.Writes))
			sp.agentChanged = true
		}
		if in.Agent.ConfirmDestructive != nil && *in.Agent.ConfirmDestructive != cur.ConfirmDestructive {
			sp.agent.ConfirmDestructive = *in.Agent.ConfirmDestructive
			sp.changes = append(sp.changes, boolChange("agent.confirm_destructive", cur.ConfirmDestructive, *in.Agent.ConfirmDestructive))
			sp.agentChanged = true
		}
		if in.Agent.BudgetPerHour != nil && *in.Agent.BudgetPerHour != cur.BudgetPerHour {
			sp.agent.BudgetPerHour = *in.Agent.BudgetPerHour
			sp.changes = append(sp.changes, Change{Kind: "settings", Action: "update", Name: "agent.budget_per_hour", Detail: fmt.Sprintf("%d -> %d", cur.BudgetPerHour, *in.Agent.BudgetPerHour)})
			sp.agentChanged = true
		}
	}
	if in.SharingEnabled != nil {
		curSharing := s.SharingEnabled(ctx, wsID)
		if *in.SharingEnabled != curSharing {
			sp.sharing = *in.SharingEnabled
			sp.sharingChanged = true
			sp.changes = append(sp.changes, boolChange("sharing_enabled", curSharing, *in.SharingEnabled))
		}
	}
	sort.Slice(sp.changes, func(i, j int) bool { return sp.changes[i].Name < sp.changes[j].Name })
	if !sp.agentChanged && !sp.sharingChanged {
		return nil, nil
	}
	return sp, nil
}

type enabledConnection struct {
	ID           string
	Name         string
	Alias        string
	RequireGroup string
	AllowedRoles []string
}

func (s *Service) enabledConnectionNames(ctx context.Context, wsID string) (map[string]enabledConnection, error) {
	rows, err := s.DB.Query(ctx, `select c.id, c.name, wc.alias, wc.require_group, wc.allowed_roles from flutics.workspace_connections wc
		join flutics.connections c on c.id = wc.connection_id where wc.workspace_id = $1 order by c.name`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]enabledConnection{}
	for rows.Next() {
		var c enabledConnection
		if err := rows.Scan(&c.ID, &c.Name, &c.Alias, &c.RequireGroup, &c.AllowedRoles); err != nil {
			return nil, err
		}
		out[strings.ToLower(c.Name)] = c
	}
	return out, rows.Err()
}

func (s *Service) planConnections(ctx context.Context, wsID string, in []configfile.Connection) ([]*connectionPlan, error) {
	available, err := s.ListAvailableConnections(ctx, wsID)
	if err != nil {
		return nil, err
	}
	availByName := map[string]string{}
	for _, c := range available {
		availByName[strings.ToLower(c.Name)] = c.ID
	}
	enabled, err := s.enabledConnectionNames(ctx, wsID)
	if err != nil {
		return nil, err
	}
	desired := append([]configfile.Connection(nil), in...)
	sort.Slice(desired, func(i, j int) bool { return strings.ToLower(desired[i].Name) < strings.ToLower(desired[j].Name) })
	plans := []*connectionPlan{}
	for _, c := range desired {
		on := c.Enabled == nil || *c.Enabled
		key := strings.ToLower(c.Name)
		if on {
			if cur, ok := enabled[key]; ok {
				wantAlias := cur.Alias
				if c.AliasSet {
					wantAlias = c.Alias
				}
				wantReq := cur.RequireGroup
				if c.RequireGroupSet {
					wantReq = c.RequireGroup
				}
				wantRoles := cur.AllowedRoles
				if c.AllowedRolesSet {
					wantRoles = c.AllowedRoles
				}
				if cur.Alias == wantAlias && cur.RequireGroup == wantReq && sameStringSet(cur.AllowedRoles, wantRoles) {
					plans = append(plans, &connectionPlan{action: "noop", id: cur.ID, name: c.Name, alias: wantAlias,
						change: Change{Kind: "connection", Action: "noop", Name: c.Name, Detail: "already enabled as " + cur.Alias}})
					continue
				}
				plans = append(plans, &connectionPlan{action: "update", id: cur.ID, name: c.Name, alias: wantAlias, requireGroup: wantReq,
					allowedRoles: wantRoles, change: Change{Kind: "connection", Action: "update", Name: c.Name,
						Detail: connectionDetail(cur, c, wantAlias, wantReq, wantRoles)}})
				continue
			}
			id, ok := availByName[key]
			if !ok {
				return nil, errf(422, "unknown connection %q", c.Name)
			}
			plans = append(plans, &connectionPlan{action: "enable", id: id, name: c.Name, alias: c.Alias, requireGroup: c.RequireGroup,
				allowedRoles: c.AllowedRoles, change: Change{Kind: "connection", Action: "enable", Name: c.Name, Detail: "as " + c.Alias}})
			continue
		}
		if cur, ok := enabled[key]; ok {
			plans = append(plans, &connectionPlan{action: "disable", id: cur.ID, name: c.Name, change: Change{Kind: "connection", Action: "disable", Name: c.Name, Detail: "was enabled as " + cur.Alias}})
			continue
		}
		plans = append(plans, &connectionPlan{action: "noop", name: c.Name,
			change:  Change{Kind: "connection", Action: "noop", Name: c.Name, Detail: "not enabled"},
			warning: fmt.Sprintf("connection %q is not enabled", c.Name)})
	}
	return plans, nil
}

func permList(perms []string) string {
	if len(perms) == 0 {
		return "(none)"
	}
	return strings.Join(perms, ", ")
}

func nameList(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

func groupDetail(cur *Group, gp *groupPlan, existingEmails []string) string {
	parts := []string{}
	if gp.nameChanged {
		parts = append(parts, fmt.Sprintf("name: %s -> %s", cur.Name, gp.name))
	}
	if gp.descChanged {
		parts = append(parts, fmt.Sprintf("description: %s -> %s", cur.Description, gp.description))
	}
	if gp.membersChange {
		add, del := setDiff(existingEmails, gp.memberEmails)
		parts = append(parts, fmt.Sprintf("members: +%s -%s", nameList(add), nameList(del)))
	}
	if gp.rolesChange {
		curRoles := make([]string, 0, len(cur.Roles))
		for _, r := range cur.Roles {
			curRoles = append(curRoles, r.Name)
		}
		add, del := setDiff(curRoles, gp.roleNames)
		parts = append(parts, fmt.Sprintf("roles: +%s -%s", nameList(add), nameList(del)))
	}
	return strings.Join(parts, "; ")
}

func boolChange(name string, old, next bool) Change {
	return Change{Kind: "settings", Action: "update", Name: name, Detail: fmt.Sprintf("%t -> %t", old, next)}
}

// connectionDetail names every field that differs, so a same-alias apply with a
// changed require_group or allowed_roles is not silently reported as a noop.
// wantReq/wantRoles are the effective values: a key the file omits keeps the
// stored one instead of clearing it.
func connectionDetail(cur enabledConnection, want configfile.Connection, wantAlias, wantReq string, wantRoles []string) string {
	parts := []string{}
	if cur.Alias != wantAlias {
		parts = append(parts, fmt.Sprintf("alias: %s -> %s", cur.Alias, wantAlias))
	}
	if cur.RequireGroup != wantReq {
		parts = append(parts, fmt.Sprintf("require_group: %q -> %q", cur.RequireGroup, wantReq))
	}
	if !sameStringSet(cur.AllowedRoles, wantRoles) {
		parts = append(parts, fmt.Sprintf("allowed_roles: %s -> %s", nameList(cur.AllowedRoles), nameList(wantRoles)))
	}
	return strings.Join(parts, "; ")
}
