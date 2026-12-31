// Package configfile parses and validates the declarative flutics.config.yaml
// document applied by `flutics apply` (MDW-30).
package configfile

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/flutics/flutics/internal/rbac"
	"gopkg.in/yaml.v3"
)

// Document is a parsed, validated config document.
type Document struct {
	APIVersion  string       `yaml:"apiVersion"`
	Workspace   string       `yaml:"workspace,omitempty"`
	Roles       []Role       `yaml:"roles,omitempty"`
	Groups      []Group      `yaml:"groups,omitempty"`
	Settings    *Settings    `yaml:"settings,omitempty"`
	Connections []Connection `yaml:"connections,omitempty"`
	Secrets     []Secret     `yaml:"secrets,omitempty"`
	Branding    *Branding    `yaml:"branding,omitempty"`
	// Identity is instance scope only: one OIDC provider and SCIM endpoint for
	// every workspace, plus the IdP-group rules that map directory groups to
	// workspace roles.
	Identity *Identity `yaml:"identity,omitempty"`
	// ApplyEnv carries values the CLI read from its environment for from_env
	// fields in this document. Never serialized to YAML.
	ApplyEnv map[string]string `yaml:"-"`
}

// EnvVarNames returns the environment variable names referenced by from_env in this document.
func (d *Document) EnvVarNames() []string {
	if d == nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}
	for _, sc := range d.Secrets {
		if sc.Value != nil {
			add(sc.Value.FromEnv)
		}
	}
	if d.Identity != nil && d.Identity.OIDC != nil && d.Identity.OIDC.ClientSecret != nil {
		add(d.Identity.OIDC.ClientSecret.FromEnv)
	}
	return names
}

// ForbiddenEnvVars are never accepted, whoever sends the value: a config file
// has no reason to name the server's own database URLs, signing keys, storage
// credentials, bootstrap passwords, or other platform secrets.
//
// FLUTICS_OIDC_CLIENT_SECRET is deliberately omitted: instance exports name it
// with identity.oidc.client_secret.from_env when the operator allowlists it.
var ForbiddenEnvVars = []string{
	"DATABASE_URL",
	"FLUTICS_DATABASE_URL",
	"FLUTICS_DATABASE_MIGRATE_URL",
	"FLUTICS_MIGRATE_DATABASE_URL",
	"FLUTICS_BACKUP_DATABASE_URL",
	"FLUTICS_ADMIN_DATABASE_URL",
	"FLUTICS_SECRET",
	"FLUTICS_PREVIOUS_SECRET",
	"FLUTICS_CELL_MASTER_KEY",
	"FLUTICS_CELL_MASTER_KEY_PREVIOUS",
	"FLUTICS_S3_ACCESS_KEY_ID",
	"FLUTICS_S3_SECRET_ACCESS_KEY",
	"FLUTICS_SEED_PASSWORD",
	"FLUTICS_WEBHOOK_SIGNING_SECRET",
	"FLUTICS_WEBHOOK_SIGNING_SECRET_PREVIOUS",
	"FLUTICS_GIT_WEBHOOK_SECRET",
	"FLUTICS_BOOTSTRAP_ADMIN_PASSWORD",
	"REDIS_URL",
	"FLUTICS_REDIS_URL",
	"FLUTICS_METRICS_TOKEN",
	"FLUTICS_UPDATER_TOKEN",
	"FLUTICS_CP_ADMIN_TOKEN",
	"FLUTICS_CELL_BILLING_ASSERTION_KEY",
	"FLUTICS_CELL_ADMIN_TOKEN_SHA256",
	// Read by the AWS SDK (S3, RDS IAM) and by libpq in pg_dump.
	"AWS_ACCESS_KEY_ID",
	"AWS_SECRET_ACCESS_KEY",
	"AWS_SESSION_TOKEN",
	"AWS_CONTAINER_AUTHORIZATION_TOKEN",
	"PGPASSWORD",
	// The CLI's own credentials, present on the machine that runs apply.
	"FLUTICS_TOKEN",
	"FLUTICS_PASSWORD",
	"FLUTICS_MARKETPLACE_TOKEN",
}

// ForbiddenEnvVar reports whether name must never appear in a config from_env,
// including FLUTICS_SECRET_<SIGN> webhook signing keys on self-hosted installs.
func ForbiddenEnvVar(name string) bool {
	if slices.Contains(ForbiddenEnvVars, name) {
		return true
	}
	return strings.HasPrefix(name, "FLUTICS_SECRET_")
}

// FilterApplyEnv keeps only non-empty values for from_env names declared in the document.
func (d *Document) FilterApplyEnv(in map[string]string) {
	if d == nil {
		return
	}
	d.ApplyEnv = nil
	allowed := map[string]bool{}
	for _, n := range d.EnvVarNames() {
		allowed[n] = true
	}
	for n, v := range in {
		if allowed[n] && v != "" {
			if d.ApplyEnv == nil {
				d.ApplyEnv = map[string]string{}
			}
			d.ApplyEnv[n] = v
		}
	}
}

// Identity is the instance-wide identity provider configuration. It lives in
// platform.yaml, never in a workspace document, and never holds a secret: the
// client secret is read from the environment named by client_secret.from_env.
type Identity struct {
	OIDC *IdentityOIDC `yaml:"oidc,omitempty"`
	// SSOEmailDomains route sign-in to the provider from an email address.
	SSOEmailDomains []string `yaml:"sso_email_domains,omitempty"`
	// Mappings grant a role in a workspace to everyone in a directory group.
	// The exported document always states the list (possibly empty), so applying
	// an export converges. An absent key keeps the stored rules; an explicit
	// empty list removes them.
	Mappings    []IdPMapping `yaml:"mappings"`
	MappingsSet bool         `yaml:"-"`
}

// IdentityOIDC has pointers so an absent key keeps the stored value.
type IdentityOIDC struct {
	Issuer       *string       `yaml:"issuer,omitempty"`
	ClientID     *string       `yaml:"client_id,omitempty"`
	ClientSecret *SecretSource `yaml:"client_secret,omitempty"`
	Enabled      *bool         `yaml:"enabled,omitempty"`
	JIT          *bool         `yaml:"jit,omitempty"`
	RequireSSO   *bool         `yaml:"require_sso,omitempty"`
	GroupsClaim  *string       `yaml:"groups_claim,omitempty"`
}

// IdPMapping is one IdP group → workspace role rule.
type IdPMapping struct {
	Group     string `yaml:"group"`
	Workspace string `yaml:"workspace"`
	Role      string `yaml:"role"`
}

// Secret declares a workspace secret whose value is read from the environment
// at apply time and never from the file, so the document is safe to commit.
// An entry with no value keeps the stored value and only reconciles metadata.
type Secret struct {
	Name        string        `yaml:"name"`
	Kind        string        `yaml:"kind,omitempty"`
	Description string        `yaml:"description,omitempty"`
	AppsMayUse  *bool         `yaml:"apps_may_use,omitempty"`
	Value       *SecretSource `yaml:"value,omitempty"`
}

// SecretSource points at the environment variable holding the value. Plain
// text values are not representable on purpose: they would land in git.
type SecretSource struct {
	FromEnv string `yaml:"from_env"`
}

// Role is a custom workspace role or a reference to a built-in role.
type Role struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description,omitempty"`
	Permissions []string `yaml:"permissions,omitempty"`
	// PermissionsSet reports whether the file mentions permissions at all.
	// An absent key leaves the stored permissions alone; an explicit empty
	// list clears them.
	PermissionsSet bool `yaml:"-"`
	// DescriptionSet reports whether the file mentions description, so a
	// hand-written partial file does not silently blank the stored text.
	DescriptionSet bool `yaml:"-"`
}

// Group is a workspace group. Members are email addresses.
type Group struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description,omitempty"`
	Roles       []string `yaml:"roles,omitempty"`
	Members     []string `yaml:"members,omitempty"`
	// Source and ExternalID preserve SCIM provenance in an imported document.
	// They are informational only; directory-managed state is determined by the
	// existing group's source, never by values supplied in the config file.
	Source     string `yaml:"source,omitempty"`
	ExternalID string `yaml:"external_id,omitempty"`
	// RolesSet and MembersSet report whether the file mentions the key. An
	// absent key keeps the stored roles/members; an explicit empty list clears
	// them. Without this an apply of a partial file would empty both.
	RolesSet   bool `yaml:"-"`
	MembersSet bool `yaml:"-"`
	// DescriptionSet is the same idea for the group description.
	DescriptionSet bool `yaml:"-"`
}

// Settings holds only the workspace settings present in the file.
type Settings struct {
	Agent          *AgentSettings `yaml:"agent,omitempty"`
	SharingEnabled *bool          `yaml:"sharing_enabled,omitempty"`
}

// AgentSettings uses pointers so an omitted key keeps its stored value.
type AgentSettings struct {
	Enabled            *bool `yaml:"enabled,omitempty"`
	Writes             *bool `yaml:"writes,omitempty"`
	ConfirmDestructive *bool `yaml:"confirm_destructive,omitempty"`
	BudgetPerHour      *int  `yaml:"budget_per_hour,omitempty"`
}

// Connection enables or disables an instance connection for the workspace.
type Connection struct {
	Name         string   `yaml:"name"`
	Alias        string   `yaml:"alias,omitempty"`
	RequireGroup string   `yaml:"require_group,omitempty"`
	AllowedRoles []string `yaml:"allowed_roles,omitempty"`
	Enabled      *bool    `yaml:"enabled,omitempty"`
	// RequireGroupSet and AllowedRolesSet report whether the file mentions the
	// key, so an omitted restriction keeps the stored value instead of clearing
	// it on re-apply.
	RequireGroupSet bool `yaml:"-"`
	AllowedRolesSet bool `yaml:"-"`
	// AliasSet reports whether the file mentions alias. An absent alias keeps
	// the stored one instead of clearing it, because apps reference the alias.
	AliasSet bool `yaml:"-"`
}

// Branding is the instance-scope subset that is safe to keep in git.
type Branding struct {
	CompanyName      *string `yaml:"company_name,omitempty"`
	PrimaryColor     *string `yaml:"primary_color,omitempty"`
	PrimaryColorDark *string `yaml:"primary_color_dark,omitempty"`
}

// ParseError is a strict parse or validation error.
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return e.Msg }

func parseErr(f string, a ...any) *ParseError { return &ParseError{fmt.Sprintf(f, a...)} }

type rawDocument struct {
	APIVersion  string      `yaml:"apiVersion"`
	Workspace   string      `yaml:"workspace"`
	Roles       []yaml.Node `yaml:"roles"`
	Groups      []yaml.Node `yaml:"groups"`
	Settings    yaml.Node   `yaml:"settings"`
	Connections []yaml.Node `yaml:"connections"`
	Secrets     []yaml.Node `yaml:"secrets"`
	Branding    yaml.Node   `yaml:"branding"`
	Identity    yaml.Node   `yaml:"identity"`
}

type rawSettings struct {
	Agent          yaml.Node `yaml:"agent"`
	SharingEnabled *bool     `yaml:"sharing_enabled"`
}

var aliasRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
var secretNameRe = aliasRe
var envVarRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
var slugClean = regexp.MustCompile(`[^a-z0-9]+`)
var fieldNotFoundRe = regexp.MustCompile(`field ([A-Za-z0-9_]+) not found`)

func slugify(s string) string {
	s = slugClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	return strings.Trim(s, "-")
}

func trimAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// strictNode decodes one YAML node with KnownFields on. Errors are rewritten
// with a field path, e.g. groups[0].rols: field rols not found.
func strictNode(path string, n *yaml.Node, dst any) error {
	b, err := yaml.Marshal(n)
	if err != nil {
		return parseErr("%s: %v", path, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return rewritePathError(path, err)
	}
	return nil
}

// nodeHasKey reports whether a YAML mapping node mentions key explicitly, so a
// reconcile can tell "absent" from "present but empty".
func nodeHasKey(n *yaml.Node, key string) bool {
	if n == nil || n.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return true
		}
	}
	return false
}

func rewritePathError(path string, err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		msg := strings.TrimPrefix(err.Error(), "yaml: ")
		if path == "" {
			return &ParseError{msg}
		}
		return parseErr("%s: %s", path, msg)
	}
	out := make([]string, 0, len(te.Errors))
	for _, raw := range te.Errors {
		msg := strings.TrimSpace(raw)
		if strings.HasPrefix(msg, "line ") {
			if i := strings.Index(msg, ": "); i >= 0 {
				msg = msg[i+2:]
			}
		}
		msg = regexp.MustCompile(` in type [^ ]+$`).ReplaceAllString(msg, "")
		full := path
		if m := fieldNotFoundRe.FindStringSubmatch(msg); m != nil {
			if full == "" {
				full = m[1]
			} else {
				full += "." + m[1]
			}
		}
		if full == "" {
			out = append(out, msg)
		} else {
			out = append(out, full+": "+msg)
		}
	}
	return &ParseError{strings.Join(out, "; ")}
}

// Parse decodes and validates a config document. Unknown keys are errors.
func Parse(b []byte) (*Document, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil, parseErr("invalid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if len(root.Content) == 0 {
		return nil, parseErr("empty config")
	}
	node := root.Content[0]
	if node.Kind != yaml.MappingNode {
		return nil, parseErr("config: expected a mapping (line %d)", node.Line)
	}
	var raw rawDocument
	if err := strictNode("", node, &raw); err != nil {
		return nil, err
	}

	doc := &Document{
		APIVersion: strings.TrimSpace(raw.APIVersion),
		Workspace:  strings.TrimSpace(raw.Workspace),
	}
	if doc.APIVersion != "" && doc.APIVersion != "flutics/v1" {
		return nil, parseErr("apiVersion: must be flutics/v1")
	}

	for i := range raw.Roles {
		var r Role
		if err := strictNode(fmt.Sprintf("roles[%d]", i), &raw.Roles[i], &r); err != nil {
			return nil, err
		}
		r.Name = strings.TrimSpace(r.Name)
		r.Description = strings.TrimSpace(r.Description)
		r.Permissions = trimAll(r.Permissions)
		r.PermissionsSet = nodeHasKey(&raw.Roles[i], "permissions")
		r.DescriptionSet = nodeHasKey(&raw.Roles[i], "description")
		doc.Roles = append(doc.Roles, r)
	}
	for i := range raw.Groups {
		var g Group
		if err := strictNode(fmt.Sprintf("groups[%d]", i), &raw.Groups[i], &g); err != nil {
			return nil, err
		}
		g.Name = strings.TrimSpace(g.Name)
		g.Description = strings.TrimSpace(g.Description)
		g.Roles = trimAll(g.Roles)
		g.Members = trimAll(g.Members)
		g.RolesSet = nodeHasKey(&raw.Groups[i], "roles")
		g.MembersSet = nodeHasKey(&raw.Groups[i], "members")
		g.DescriptionSet = nodeHasKey(&raw.Groups[i], "description")
		doc.Groups = append(doc.Groups, g)
	}
	if raw.Settings.Kind != 0 {
		var rs rawSettings
		if err := strictNode("settings", &raw.Settings, &rs); err != nil {
			return nil, err
		}
		st := &Settings{SharingEnabled: rs.SharingEnabled}
		if rs.Agent.Kind != 0 {
			var ag AgentSettings
			if err := strictNode("settings.agent", &rs.Agent, &ag); err != nil {
				return nil, err
			}
			st.Agent = &ag
		}
		doc.Settings = st
	}
	for i := range raw.Connections {
		var c Connection
		if err := strictNode(fmt.Sprintf("connections[%d]", i), &raw.Connections[i], &c); err != nil {
			return nil, err
		}
		c.Name = strings.TrimSpace(c.Name)
		c.Alias = strings.TrimSpace(c.Alias)
		c.RequireGroup = strings.TrimSpace(c.RequireGroup)
		c.AllowedRoles = trimAll(c.AllowedRoles)
		c.RequireGroupSet = nodeHasKey(&raw.Connections[i], "require_group")
		c.AllowedRolesSet = nodeHasKey(&raw.Connections[i], "allowed_roles")
		c.AliasSet = nodeHasKey(&raw.Connections[i], "alias")
		doc.Connections = append(doc.Connections, c)
	}
	for i := range raw.Secrets {
		var sc Secret
		if err := strictNode(fmt.Sprintf("secrets[%d]", i), &raw.Secrets[i], &sc); err != nil {
			return nil, err
		}
		sc.Name = strings.TrimSpace(sc.Name)
		sc.Kind = strings.TrimSpace(sc.Kind)
		sc.Description = strings.TrimSpace(sc.Description)
		if sc.Value != nil {
			sc.Value.FromEnv = strings.TrimSpace(sc.Value.FromEnv)
		}
		doc.Secrets = append(doc.Secrets, sc)
	}
	if raw.Branding.Kind != 0 {
		var br Branding
		if err := strictNode("branding", &raw.Branding, &br); err != nil {
			return nil, err
		}
		doc.Branding = &br
	}
	if raw.Identity.Kind != 0 {
		var id rawIdentity
		if err := strictNode("identity", &raw.Identity, &id); err != nil {
			return nil, err
		}
		out := &Identity{}
		if id.SSOEmailDomains.Kind != 0 {
			domains, err := parseDomainList("identity.sso_email_domains", &id.SSOEmailDomains)
			if err != nil {
				return nil, err
			}
			out.SSOEmailDomains = trimAll(domains)
		}
		if id.OIDC.Kind != 0 {
			var o IdentityOIDC
			if err := strictNode("identity.oidc", &id.OIDC, &o); err != nil {
				return nil, err
			}
			if o.ClientSecret != nil {
				o.ClientSecret.FromEnv = strings.TrimSpace(o.ClientSecret.FromEnv)
			}
			out.OIDC = &o
		}
		for i := range id.Mappings {
			var m IdPMapping
			if err := strictNode(fmt.Sprintf("identity.mappings[%d]", i), &id.Mappings[i], &m); err != nil {
				return nil, err
			}
			m.Group = strings.TrimSpace(m.Group)
			m.Workspace = strings.TrimSpace(m.Workspace)
			m.Role = strings.TrimSpace(m.Role)
			out.Mappings = append(out.Mappings, m)
		}
		out.MappingsSet = nodeHasKey(&raw.Identity, "mappings")
		doc.Identity = out
	}

	if err := validate(doc); err != nil {
		return nil, err
	}
	return doc, nil
}

type rawIdentity struct {
	OIDC yaml.Node `yaml:"oidc"`
	// One string of whitespace/comma separated domains, or a list of them.
	SSOEmailDomains yaml.Node   `yaml:"sso_email_domains"`
	Mappings        []yaml.Node `yaml:"mappings"`
}

func parseDomainList(path string, n *yaml.Node) ([]string, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		return strings.FieldsFunc(n.Value, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		}), nil
	case yaml.SequenceNode:
		out := make([]string, 0, len(n.Content))
		for _, c := range n.Content {
			if c.Kind != yaml.ScalarNode {
				return nil, parseErr("%s: must be a list of domains", path)
			}
			out = append(out, c.Value)
		}
		return out, nil
	default:
		return nil, parseErr("%s: must be a domain or a list of domains", path)
	}
}

func validate(doc *Document) error {
	roles := map[string]bool{}
	for i, r := range doc.Roles {
		if r.Name == "" {
			return parseErr("roles[%d].name: is required", i)
		}
		key := strings.ToLower(r.Name)
		if roles[key] {
			return parseErr("roles[%d].name: duplicate role %q", i, r.Name)
		}
		roles[key] = true
		for _, p := range r.Permissions {
			if !rbac.Valid(p) {
				return parseErr("roles[%d].permissions: unknown permission %q", i, p)
			}
		}
	}

	builtin := map[string]bool{}
	for _, b := range rbac.Builtin {
		builtin[strings.ToLower(b.Name)] = true
	}
	groups := map[string]bool{}
	slugs := map[string]bool{}
	for i, g := range doc.Groups {
		if g.Name == "" {
			return parseErr("groups[%d].name: is required", i)
		}
		key := strings.ToLower(g.Name)
		if groups[key] {
			return parseErr("groups[%d].name: duplicate group %q", i, g.Name)
		}
		slug := slugify(g.Name)
		if slug == "" {
			return parseErr("groups[%d].name: must produce a stable slug", i)
		}
		if slugs[slug] {
			return parseErr("groups[%d].name: duplicate group slug %q", i, slug)
		}
		groups[key] = true
		slugs[slug] = true
		for _, r := range g.Roles {
			if !roles[strings.ToLower(r)] && !builtin[strings.ToLower(r)] {
				return parseErr("groups[%d].roles: unknown role %q", i, r)
			}
		}
		for _, m := range g.Members {
			if !strings.Contains(m, "@") {
				return parseErr("groups[%d].members: %q is not an email address", i, m)
			}
		}
	}

	if doc.Settings != nil && doc.Settings.Agent != nil {
		if b := doc.Settings.Agent.BudgetPerHour; b != nil && (*b < 1 || *b > 100000) {
			return parseErr("settings.agent.budget_per_hour: must be between 1 and 100000")
		}
	}

	conns := map[string]bool{}
	for i, c := range doc.Connections {
		if c.Name == "" {
			return parseErr("connections[%d].name: is required", i)
		}
		key := strings.ToLower(c.Name)
		if conns[key] {
			return parseErr("connections[%d].name: duplicate connection %q", i, c.Name)
		}
		conns[key] = true
		enabled := c.Enabled == nil || *c.Enabled
		if enabled && c.Alias == "" {
			return parseErr("connections[%d].alias: is required when enabled", i)
		}
		if c.Alias != "" && !aliasRe.MatchString(c.Alias) {
			return parseErr("connections[%d].alias: must match %s", i, aliasRe.String())
		}
	}

	secrets := map[string]bool{}
	for i, sc := range doc.Secrets {
		if sc.Name == "" {
			return parseErr("secrets[%d].name: is required", i)
		}
		if !secretNameRe.MatchString(sc.Name) {
			return parseErr("secrets[%d].name: must match %s", i, secretNameRe.String())
		}
		key := strings.ToLower(sc.Name)
		if secrets[key] {
			return parseErr("secrets[%d].name: duplicate secret %q", i, sc.Name)
		}
		secrets[key] = true
		if sc.Value != nil {
			if sc.Value.FromEnv == "" {
				return parseErr("secrets[%d].value.from_env: is required; a value must come from the environment, never from the file", i)
			}
			if !envVarRe.MatchString(sc.Value.FromEnv) {
				return parseErr("secrets[%d].value.from_env: must be an upper-case environment variable name, e.g. SNOWFLAKE_PASSWORD", i)
			}
		}
	}
	if doc.Identity != nil {
		// Identity is instance scope; a tenant document that carries it would
		// silently configure every workspace from one tenant's file.
		if doc.Workspace != "" {
			return parseErr("identity: is instance scope and belongs in platform.yaml, not a workspace document")
		}
		if o := doc.Identity.OIDC; o != nil {
			if o.Issuer != nil && strings.TrimSpace(*o.Issuer) != "" && !strings.HasPrefix(strings.TrimSpace(*o.Issuer), "https://") {
				return parseErr("identity.oidc.issuer: must be an https URL")
			}
			if o.ClientSecret != nil {
				if o.ClientSecret.FromEnv == "" {
					return parseErr("identity.oidc.client_secret.from_env: is required; the secret is read from the environment, never from the file")
				}
				if !envVarRe.MatchString(o.ClientSecret.FromEnv) {
					return parseErr("identity.oidc.client_secret.from_env: must be an upper-case environment variable name, e.g. FLUTICS_OIDC_CLIENT_SECRET")
				}
			}
		}
		for i, d := range doc.Identity.SSOEmailDomains {
			if !strings.Contains(d, ".") || strings.ContainsAny(d, "@/\\ ") {
				return parseErr("identity.sso_email_domains[%d]: %q is not an email domain", i, d)
			}
		}
		seen := map[string]bool{}
		for i, m := range doc.Identity.Mappings {
			if m.Group == "" {
				return parseErr("identity.mappings[%d].group: is required", i)
			}
			if m.Workspace == "" {
				return parseErr("identity.mappings[%d].workspace: is required", i)
			}
			if m.Role == "" {
				return parseErr("identity.mappings[%d].role: is required", i)
			}
			key := strings.ToLower(m.Group) + "\x00" + strings.ToLower(m.Workspace) + "\x00" + strings.ToLower(m.Role)
			if seen[key] {
				return parseErr("identity.mappings[%d]: duplicate rule for group %q in workspace %q", i, m.Group, m.Workspace)
			}
			seen[key] = true
		}
	}
	return nil
}
