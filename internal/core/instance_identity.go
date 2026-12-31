package core

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/flutics/flutics/internal/configfile"
)

// Instance identity (MDW-106): one OIDC provider, one SSO domain list and one
// rule list for every workspace, reconciled from platform.yaml the same way
// workspace documents are. The client secret is write-only: the document names
// the environment variable, never a value.

// InstanceIdentityView is the admin API shape: the provider plus the rules.
type InstanceIdentityView struct {
	OIDC          *IdPConfig        `json:"oidc"`
	Mappings      []IdPGroupMapping `json:"mappings"`
	ScimBaseURL   string            `json:"scim_base_url"`
	ScimTokens    []SCIMToken       `json:"scim_tokens"`
	LoginURL      string            `json:"login_url"`
	RedirectURI   string            `json:"redirect_uri"`
	MigrationWarn string            `json:"migration_warning,omitempty"`
}

func (s *Service) GetInstanceIdentity(ctx context.Context) (*InstanceIdentityView, error) {
	cfg, err := s.GetIdP(ctx, "", false)
	if err != nil {
		return nil, err
	}
	maps, err := s.ListIdPGroupMappings(ctx)
	if err != nil {
		return nil, err
	}
	toks, err := s.ListSCIMTokens(ctx, "")
	if err != nil {
		return nil, err
	}
	v := &InstanceIdentityView{
		OIDC: cfg, Mappings: maps, ScimTokens: toks,
		ScimBaseURL: s.Cfg.PublicURL + "/scim/v2",
		LoginURL:    s.Cfg.PublicURL + "/sso/" + InstanceSSOSlug + "/login",
		RedirectURI: s.Cfg.PublicURL + "/sso/callback",
	}
	if warn, _ := s.instanceMigrationWarning(ctx); warn != "" {
		v.MigrationWarn = warn
	}
	return v, nil
}

// instanceMigrationWarning is the note migration 0044 records when workspaces used
// different providers and the instance provider had to stay off.
func (s *Service) instanceMigrationWarning(ctx context.Context) (string, error) {
	var warning string
	err := s.DB.QueryRow(ctx, `select coalesce(config->>'warning','') from flutics.instance_settings where key = 'sso_migration'`).Scan(&warning)
	if noRows(err) {
		return "", nil
	}
	return warning, err
}

// SetInstanceIdentity stores the provider and replaces the rule list.
func (s *Service) SetInstanceIdentity(ctx context.Context, actorID string, cfg *IdPConfig, mappings []configfile.IdPMapping) (*ApplyResult, error) {
	if cfg != nil {
		if err := s.PutIdP(ctx, "", cfg); err != nil {
			return nil, err
		}
		s.Audit(ctx, "", actorID, "user", "identity.update", "", map[string]any{"issuer": cfg.Issuer, "enabled": cfg.Enabled})
	}
	granted, revoked, err := s.SetIdPGroupMappings(ctx, mappings)
	if err != nil {
		return nil, err
	}
	res := &ApplyResult{OK: true, Changes: []Change{}}
	if granted > 0 || revoked > 0 {
		res.Changes = append(res.Changes, Change{Kind: "identity", Action: "update", Name: "mappings",
			Detail: grantedRevokedDetail(granted, revoked)})
	}
	return res, nil
}

func grantedRevokedDetail(granted, revoked int) string {
	parts := []string{}
	if granted > 0 {
		parts = append(parts, "granted "+strconv.Itoa(granted))
	}
	if revoked > 0 {
		parts = append(parts, "revoked "+strconv.Itoa(revoked))
	}
	return strings.Join(parts, ", ")
}

func boolDetail(name string, old, next bool) string {
	if old == next {
		return name + ": unchanged"
	}
	return name + ": " + strconv.FormatBool(old) + " -> " + strconv.FormatBool(next)
}

// PlanInstanceIdentity computes the identity part of an instance plan: which
// provider fields differ and which rules would be created or removed.
func (s *Service) PlanInstanceIdentity(ctx context.Context, doc *configfile.Document) ([]Change, []string, error) {
	changes := []Change{}
	warnings := []string{}
	if doc == nil || doc.Identity == nil {
		return changes, warnings, nil
	}
	in := doc.Identity
	if in.OIDC != nil {
		cur, err := s.GetIdP(ctx, "", true)
		if err != nil {
			return nil, nil, err
		}
		next := *cur
		parts := []string{}
		if v := in.OIDC.Issuer; v != nil && strings.TrimRight(strings.TrimSpace(*v), "/") != cur.Issuer {
			parts = append(parts, "issuer: "+cur.Issuer+" -> "+strings.TrimRight(strings.TrimSpace(*v), "/"))
			next.Issuer = strings.TrimRight(strings.TrimSpace(*v), "/")
		}
		if v := in.OIDC.ClientID; v != nil && strings.TrimSpace(*v) != cur.ClientID {
			parts = append(parts, "client_id: "+cur.ClientID+" -> "+strings.TrimSpace(*v))
			next.ClientID = strings.TrimSpace(*v)
		}
		if v := in.OIDC.Enabled; v != nil && *v != cur.Enabled {
			parts = append(parts, boolDetail("enabled", cur.Enabled, *v))
			next.Enabled = *v
		}
		if v := in.OIDC.JIT; v != nil && *v != cur.JIT {
			parts = append(parts, boolDetail("jit", cur.JIT, *v))
			next.JIT = *v
		}
		if v := in.OIDC.RequireSSO; v != nil && *v != cur.RequireSSO {
			parts = append(parts, boolDetail("require_sso", cur.RequireSSO, *v))
			next.RequireSSO = *v
		}
		if v := in.OIDC.GroupsClaim; v != nil && strings.TrimSpace(*v) != cur.GroupsClaim {
			parts = append(parts, "groups_claim: "+cur.GroupsClaim+" -> "+strings.TrimSpace(*v))
			next.GroupsClaim = strings.TrimSpace(*v)
		}
		// A declared client secret is compared by value, never echoed. An equal
		// secret is a noop, so CI re-applies converge without re-sealing it.
		if in.OIDC.ClientSecret != nil {
			raw, err := s.lookupConfigEnv(doc, in.OIDC.ClientSecret.FromEnv)
			if err != nil {
				return nil, nil, err
			}
			if raw == "" {
				if !cur.HasSecret {
					warnings = append(warnings, "identity.oidc.client_secret does not exist and "+in.OIDC.ClientSecret.FromEnv+" is not set; skipped")
				}
			} else if !cur.HasSecret {
				parts = append(parts, "client_secret: value from $"+in.OIDC.ClientSecret.FromEnv)
			} else if raw != cur.ClientSecret {
				parts = append(parts, "client_secret: rotated from $"+in.OIDC.ClientSecret.FromEnv)
			}
		}
		if len(parts) > 0 {
			changes = append(changes, Change{Kind: "identity", Action: "update", Name: "oidc", Detail: strings.Join(parts, "; ")})
		}
	}
	curDomains, err := s.listSSOEmailDomains(ctx, "")
	if err != nil {
		return nil, nil, err
	}
	if in.SSOEmailDomains != nil {
		want := append([]string(nil), in.SSOEmailDomains...)
		sort.Strings(want)
		have := append([]string(nil), curDomains...)
		sort.Strings(have)
		if !sameStringSet(have, want) {
			add, del := setDiff(have, want)
			changes = append(changes, Change{Kind: "identity", Action: "update", Name: "sso_email_domains",
				Detail: "domains: +" + nameList(add) + " -" + nameList(del)})
		}
	}
	if in.MappingsSet {
		mapChanges, err := s.planIdPMappings(ctx, in.Mappings)
		if err != nil {
			return nil, nil, err
		}
		changes = append(changes, mapChanges...)
	}
	return changes, warnings, nil
}

// planIdPMappings reports rule list drift without touching anything. It also
// resolves the references, so a dry run fails on an unknown workspace or role
// instead of discovering it halfway through an apply.
func (s *Service) planIdPMappings(ctx context.Context, in []configfile.IdPMapping) ([]Change, error) {
	for _, m := range in {
		var wsID string
		if err := s.DB.QueryRow(ctx, `select id::text from flutics.workspaces where slug = $1`, m.Workspace).Scan(&wsID); err != nil {
			if noRows(err) {
				return nil, errf(422, "unknown workspace %q in IdP mapping", m.Workspace)
			}
			return nil, err
		}
		var roleID string
		if err := s.DB.QueryRow(ctx, `select id::text from flutics.roles
			where lower(name) = lower($1) and (workspace_id is null or workspace_id = $2) limit 1`, m.Role, wsID).Scan(&roleID); err != nil {
			if noRows(err) {
				return nil, errf(422, "unknown role %q in IdP mapping", m.Role)
			}
			return nil, err
		}
	}
	cur, err := s.ListIdPGroupMappings(ctx)
	if err != nil {
		return nil, err
	}
	key := func(m configfile.IdPMapping) string {
		return strings.ToLower(m.Group) + "\x00" + strings.ToLower(m.Workspace) + "\x00" + strings.ToLower(m.Role)
	}
	have := map[string]IdPGroupMapping{}
	for _, m := range cur {
		have[key(configfile.IdPMapping{Group: m.GroupKey, Workspace: m.Workspace, Role: m.Role})] = m
	}
	changes := []Change{}
	seen := map[string]bool{}
	for _, m := range in {
		k := key(m)
		label := m.Group + " -> " + m.Workspace + "/" + m.Role
		if _, ok := have[k]; ok {
			seen[k] = true
			continue
		}
		changes = append(changes, Change{Kind: "identity", Action: "create", Name: "mapping", Detail: label})
		seen[k] = true
	}
	removed := []string{}
	for k, m := range have {
		if !seen[k] {
			removed = append(removed, m.GroupKey+" -> "+m.Workspace+"/"+m.Role)
		}
	}
	sort.Strings(removed)
	for _, r := range removed {
		changes = append(changes, Change{Kind: "identity", Action: "delete", Name: "mapping", Detail: r})
	}
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Action != changes[j].Action {
			return changes[i].Action < changes[j].Action
		}
		return changes[i].Detail < changes[j].Detail
	})
	return changes, nil
}

// ApplyInstanceIdentity reconciles the identity part of a platform document.
func (s *Service) ApplyInstanceIdentity(ctx context.Context, actorID string, doc *configfile.Document, dryRun bool) (*ApplyResult, error) {
	if doc.Identity == nil {
		return &ApplyResult{OK: true, DryRun: dryRun, Changes: []Change{}}, nil
	}
	in := doc.Identity
	changes, warnings, err := s.PlanInstanceIdentity(ctx, doc)
	if err != nil {
		return nil, err
	}
	res := &ApplyResult{OK: true, DryRun: dryRun, Changes: changes, Warnings: warnings}
	if dryRun || len(changes) == 0 {
		return res, nil
	}
	next, err := s.GetIdP(ctx, "", true)
	if err != nil {
		return nil, err
	}
	if in.OIDC != nil {
		if v := in.OIDC.Issuer; v != nil {
			next.Issuer = strings.TrimRight(strings.TrimSpace(*v), "/")
		}
		if v := in.OIDC.ClientID; v != nil {
			next.ClientID = strings.TrimSpace(*v)
		}
		if in.OIDC.ClientSecret != nil {
			raw, err := s.lookupConfigEnv(doc, in.OIDC.ClientSecret.FromEnv)
			if err != nil {
				return nil, err
			}
			if raw != "" {
				next.ClientSecret = raw
			}
		}
		if v := in.OIDC.Enabled; v != nil {
			next.Enabled = *v
		}
		if v := in.OIDC.JIT; v != nil {
			next.JIT = *v
		}
		if v := in.OIDC.RequireSSO; v != nil {
			next.RequireSSO = *v
		}
		if v := in.OIDC.GroupsClaim; v != nil {
			next.GroupsClaim = strings.TrimSpace(*v)
		}
		// An absent sso_email_domains key leaves the stored list alone, so a
		// partial document (or an export that omits it) never clears discovery.
		if in.SSOEmailDomains != nil {
			next.SSOEmailDomains = SSOEmailDomainList(in.SSOEmailDomains)
		}
		if err := s.PutIdP(ctx, "", next); err != nil {
			return nil, err
		}
	} else if in.SSOEmailDomains != nil {
		// No provider section: writing an empty provider row here would shadow
		// the FLUTICS_OIDC_* fallback for the whole instance.
		if err := s.SetSSOEmailDomains(ctx, "", in.SSOEmailDomains); err != nil {
			return nil, err
		}
	}
	if !in.MappingsSet {
		return res, nil
	}
	granted, revoked, err := s.SetIdPGroupMappings(ctx, in.Mappings)
	if err != nil {
		return nil, err
	}
	if granted > 0 || revoked > 0 {
		res.Changes = append(res.Changes, Change{Kind: "identity", Action: "update", Name: "mappings",
			Detail: grantedRevokedDetail(granted, revoked)})
	}
	return res, nil
}

// ExportInstanceIdentity serializes the provider and rules into a document that
// re-applies as a noop. The client secret is exported as its environment
// variable name only when the deployment already got it from there.
func (s *Service) ExportInstanceIdentity(ctx context.Context, doc *configfile.Document) []string {
	warnings := []string{}
	// Include an explicit empty list so applying an export also removes rules
	// that have since been deleted from the instance.
	doc.Identity = &configfile.Identity{Mappings: []configfile.IdPMapping{}, MappingsSet: true}
	cfg, err := s.GetIdP(ctx, "", false)
	if err != nil {
		return append(warnings, "could not read the identity provider: "+err.Error())
	}
	if cfg.Issuer != "" || cfg.HasSecret {
		enabled, jit, requireSSO := cfg.Enabled, cfg.JIT, cfg.RequireSSO
		issuer, clientID, groupsClaim := cfg.Issuer, cfg.ClientID, cfg.GroupsClaim
		oidc := &configfile.IdentityOIDC{
			Issuer: &issuer, ClientID: &clientID, Enabled: &enabled, JIT: &jit,
			RequireSSO: &requireSSO, GroupsClaim: &groupsClaim,
		}
		if cfg.Global {
			// The deployment reads its provider from FLUTICS_OIDC_*; exporting
			// those values as settings would move the source of truth into git.
			oidc = nil
			warnings = append(warnings, "single sign-on comes from FLUTICS_OIDC_*; it is not exported, so the file cannot change it")
		} else if cfg.HasSecret {
			if _, err := s.lookupConfigEnv(nil, "FLUTICS_OIDC_CLIENT_SECRET"); err == nil {
				oidc.ClientSecret = &configfile.SecretSource{FromEnv: "FLUTICS_OIDC_CLIENT_SECRET"}
				warnings = append(warnings, "identity.oidc.client_secret is exported as $FLUTICS_OIDC_CLIENT_SECRET; export that variable on apply or the stored secret is left alone")
			} else {
				warnings = append(warnings, "identity.oidc.client_secret is not exported; the stored secret is left alone on apply")
			}
		}
		if oidc != nil {
			doc.Identity = &configfile.Identity{OIDC: oidc}
		}
	}
	domains, err := s.listSSOEmailDomains(ctx, "")
	if err != nil {
		return append(warnings, "could not read SSO email domains: "+err.Error())
	}
	if doc.Identity == nil && len(domains) > 0 {
		doc.Identity = &configfile.Identity{}
	}
	if doc.Identity != nil {
		doc.Identity.SSOEmailDomains = domains
	}
	maps, err := s.ListIdPGroupMappings(ctx)
	if err != nil {
		return append(warnings, "could not read IdP mappings: "+err.Error())
	}
	if len(maps) > 0 {
		if doc.Identity == nil {
			doc.Identity = &configfile.Identity{}
		}
		for _, m := range maps {
			doc.Identity.Mappings = append(doc.Identity.Mappings, configfile.IdPMapping{Group: m.GroupKey, Workspace: m.Workspace, Role: m.Role})
		}
	}
	return warnings
}
