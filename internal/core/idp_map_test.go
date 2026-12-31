package core

import (
	"os"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/configfile"
	"gopkg.in/yaml.v3"
)

func mappedRole(t *testing.T, f *fixture, ws *Workspace, name string) string {
	t.Helper()
	roles, err := f.s.ListRoles(ctx, ws.ID)
	must(t, err)
	for _, r := range roles {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("role %s missing", name)
	return ""
}

// renderConfig is what an operator sees after `flutics infra import`: the YAML
// committed to git, so a leak here is a leak in the repository.
func renderConfig(t *testing.T, doc *configfile.Document) string {
	t.Helper()
	b, err := yaml.Marshal(doc)
	must(t, err)
	return string(b)
}

func userRoleNames(t *testing.T, f *fixture, ws *Workspace, userID string) []string {
	t.Helper()
	var names []string
	rows, err := f.s.DB.Query(ctx, `select r.name from flutics.role_bindings rb join flutics.roles r on r.id = rb.role_id
		where rb.workspace_id = $1 and rb.subject_type = 'user' and rb.subject_id = $2 order by r.name`, ws.ID, userID)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		names = append(names, n)
	}
	return names
}

// A rule creates the membership and the role, and removes both when the IdP
// stops reporting the group.
func TestIdPRulesGrantAndRevoke(t *testing.T) {
	f := setup(t)
	dana, err := f.s.CreateUser(ctx, f.org, "dana@t.test", "dana", "", "local", nil)
	must(t, err)
	viewer := mappedRole(t, f, f.wsA, "Viewer")
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"},
	}); err != nil {
		t.Fatal(err)
	}
	if f.s.IsMember(ctx, f.wsA.ID, dana.ID) {
		t.Fatal("dana starts outside ws-a")
	}
	granted, revoked, err := f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"})
	must(t, err)
	if granted != 1 || revoked != 0 {
		t.Fatalf("granted=%d revoked=%d", granted, revoked)
	}
	if !f.s.IsMember(ctx, f.wsA.ID, dana.ID) {
		t.Fatal("rule must add the membership")
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("roles = %v", got)
	}
	if viewer == "" {
		t.Fatal("viewer role id missing")
	}

	// Idempotent: the same claim again changes nothing and grants nothing twice.
	granted, revoked, err = f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"})
	must(t, err)
	if granted != 0 || revoked != 0 {
		t.Fatalf("re-apply granted=%d revoked=%d", granted, revoked)
	}

	// The IdP drops the group: the rule's grant and the membership go.
	granted, revoked, err = f.s.SetIdPGroupMembership(ctx, dana.ID, nil)
	must(t, err)
	if granted != 0 || revoked != 1 {
		t.Fatalf("revoke granted=%d revoked=%d", granted, revoked)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 0 {
		t.Fatalf("roles after revoke = %v", got)
	}
	if f.s.IsMember(ctx, f.wsA.ID, dana.ID) {
		t.Fatal("rule-added membership must go with the grant")
	}
}

// A role an admin granted by hand survives every rule change, and so does a
// membership that has another reason to exist.
func TestIdPRulesPreserveManualGrants(t *testing.T) {
	f := setup(t)
	must(t, f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.alice.ID, []string{mappedRole(t, f, f.wsA, "Viewer")}))
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Admin"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMembership(ctx, f.alice.ID, []string{"data-team"}); err != nil {
		t.Fatal(err)
	}
	if got := userRoleNames(t, f, f.wsA, f.alice.ID); len(got) != 2 {
		t.Fatalf("roles = %v", got)
	}
	// Removing the rule-managed Admin by hand and syncing again re-creates it,
	// because the rule still selects the person.
	if err := f.s.SetSubjectRoles(ctx, f.wsA.ID, "user", f.alice.ID, []string{mappedRole(t, f, f.wsA, "Viewer")}); err != nil {
		t.Fatal(err)
	}
	if granted, _, err := f.s.SetIdPGroupMembership(ctx, f.alice.ID, []string{"data-team"}); err != nil || granted != 1 {
		t.Fatalf("re-grant after manual removal: granted=%d err=%v", granted, err)
	}
	if got := userRoleNames(t, f, f.wsA, f.alice.ID); len(got) != 2 {
		t.Fatalf("rule role not restored: %v", got)
	}
	// The group goes away: only the rule's Admin is revoked.
	if _, revoked, err := f.s.SetIdPGroupMembership(ctx, f.alice.ID, nil); err != nil || revoked != 1 {
		t.Fatalf("revoked=%d err=%v", revoked, err)
	}
	if got := userRoleNames(t, f, f.wsA, f.alice.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("manual role lost: %v", got)
	}
	if !f.s.IsMember(ctx, f.wsA.ID, f.alice.ID) {
		t.Fatal("manual membership must survive")
	}
}

// Removing a rule in the file takes away what it granted, without a sign-in.
func TestIdPMappingsRemovalRevokes(t *testing.T) {
	f := setup(t)
	dana, err := f.s.CreateUser(ctx, f.org, "dana@t.test", "dana", "", "local", nil)
	must(t, err)
	maps := []configfile.IdPMapping{{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"}}
	if _, _, err := f.s.SetIdPGroupMappings(ctx, maps); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMappings(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 0 {
		t.Fatalf("roles after rule removal = %v", got)
	}
}

// A group membership an admin made by hand is not a role binding, so rules
// never touch it.
func TestIdPRulesLeaveManualGroupsAlone(t *testing.T) {
	f := setup(t)
	groups, err := f.s.ListGroups(ctx, f.wsA.ID)
	must(t, err)
	var salesOps string
	for _, g := range groups {
		if g.Name == "Sales Ops" {
			salesOps = g.ID
		}
	}
	if salesOps == "" {
		t.Fatal("fixture group missing")
	}
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMembership(ctx, f.carol.ID, []string{"data-team"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMembership(ctx, f.carol.ID, nil); err != nil {
		t.Fatal(err)
	}
	still, err := f.s.GetGroup(ctx, f.wsA.ID, salesOps)
	must(t, err)
	found := false
	for _, m := range still.Members {
		if m.ID == f.carol.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("manual group membership was revoked by a rule")
	}
}

// One instance provider serves every workspace, and the rule list round-trips
// through platform.yaml as a no-op.
func TestInstanceIdentityApplyIdempotent(t *testing.T) {
	f := setup(t)
	doc := parseConfig(t, `
apiVersion: flutics/v1
identity:
  oidc:
    issuer: https://idp.test
    client_id: flutics-client
    enabled: true
    jit: true
    groups_claim: groups
  sso_email_domains: [t.test]
  mappings:
    - group: data-team
      workspace: ws-a
      role: Viewer
`)
	first, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false)
	must(t, err)
	if len(first.Changes) == 0 {
		t.Fatal("first apply must plan changes")
	}
	cfg, err := f.s.GetIdP(ctx, "", false)
	must(t, err)
	if !cfg.Instance || cfg.Issuer != "https://idp.test" || cfg.ClientID != "flutics-client" || !cfg.Enabled || !cfg.JIT {
		t.Fatalf("instance provider = %+v", cfg)
	}
	if len(cfg.SSOEmailDomains) != 1 || cfg.SSOEmailDomains[0] != "t.test" {
		t.Fatalf("domains = %v", cfg.SSOEmailDomains)
	}
	maps, err := f.s.ListIdPGroupMappings(ctx)
	must(t, err)
	if len(maps) != 1 || maps[0].GroupKey != "data-team" || maps[0].Role != "Viewer" || maps[0].Workspace != "ws-a" {
		t.Fatalf("mappings = %+v", maps)
	}

	second, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false)
	must(t, err)
	if len(second.Changes) != 0 {
		t.Fatalf("second apply must be a no-op, got %+v", second.Changes)
	}
	// Dry-run agrees with the real plan.
	plan, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, true)
	must(t, err)
	if len(plan.Changes) != 0 {
		t.Fatalf("dry-run drifted: %+v", plan.Changes)
	}
}

// The exported instance document re-applies as a no-op and never contains the
// client secret.
func TestInstanceIdentityExportRoundTrips(t *testing.T) {
	f := setup(t)
	secret := "super-secret-value-123"
	if _, err := f.s.SetInstanceIdentity(ctx, f.owner.ID, &IdPConfig{
		Issuer: "https://idp.test", ClientID: "cid", ClientSecret: secret, Enabled: true, GroupsClaim: "groups",
		SSOEmailDomains: SSOEmailDomainList{"t.test"},
	}, []configfile.IdPMapping{{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"}}); err != nil {
		t.Fatal(err)
	}
	exp, err := f.s.ExportInstanceConfig(ctx)
	must(t, err)
	raw := renderConfig(t, exp.Document)
	if strings.Contains(raw, secret) {
		t.Fatalf("export leaked the client secret:\n%s", raw)
	}
	if strings.Contains(raw, "client_secret:") {
		t.Fatalf("default export must omit client_secret:\n%s", raw)
	}
	doc, err := configfile.Parse([]byte(raw))
	must(t, err)
	res, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false)
	must(t, err)
	if len(res.Changes) != 0 {
		t.Fatalf("exported document drifted: %+v", res.Changes)
	}
	// The stored secret survived: the export named a variable that was unset,
	// and an unset variable must never clear a live secret.
	cfg, err := f.s.GetIdP(ctx, "", true)
	must(t, err)
	if cfg.ClientSecret != secret {
		t.Fatalf("stored secret changed to %q", cfg.ClientSecret)
	}
}

func TestInstanceIdentityExportIncludesEmptyMappings(t *testing.T) {
	f := setup(t)
	if _, err := f.s.SetInstanceIdentity(ctx, f.owner.ID, nil,
		[]configfile.IdPMapping{{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.SetInstanceIdentity(ctx, f.owner.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	exp, err := f.s.ExportInstanceConfig(ctx)
	must(t, err)
	raw := renderConfig(t, exp.Document)
	doc, err := configfile.Parse([]byte(raw))
	must(t, err)
	if !doc.Identity.MappingsSet || len(doc.Identity.Mappings) != 0 {
		t.Fatalf("export did not preserve an explicit empty mapping list: %s", raw)
	}
	// The source of the export has no rules; restore one after exporting, then
	// verify applying the exported empty list removes it.
	if _, err := f.s.SetInstanceIdentity(ctx, f.owner.ID, nil,
		[]configfile.IdPMapping{{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false); err != nil {
		t.Fatal(err)
	}
	maps, err := f.s.ListIdPGroupMappings(ctx)
	must(t, err)
	if len(maps) != 0 {
		t.Fatalf("applying exported empty rules left mappings: %+v", maps)
	}
}

func TestInstanceIdentityExportWithAllowlistedFromEnv(t *testing.T) {
	f := setup(t)
	f.s.Cfg.ConfigEnvAllowlist = []string{"FLUTICS_OIDC_CLIENT_SECRET"}
	secret := "super-secret-value-456"
	if _, err := f.s.SetInstanceIdentity(ctx, f.owner.ID, &IdPConfig{
		Issuer: "https://idp.test", ClientID: "cid", ClientSecret: secret, Enabled: true,
	}, nil); err != nil {
		t.Fatal(err)
	}
	exp, err := f.s.ExportInstanceConfig(ctx)
	must(t, err)
	raw := renderConfig(t, exp.Document)
	if !strings.Contains(raw, "from_env") || !strings.Contains(raw, "FLUTICS_OIDC_CLIENT_SECRET") {
		t.Fatalf("allowlisted export must name the environment variable:\n%s", raw)
	}
}

// A secret exported as from_env is read on apply, so a rotation in CI lands
// without the value ever entering the file.
func TestInstanceIdentitySecretFromEnv(t *testing.T) {
	f := setup(t)
	f.s.Cfg.ConfigEnvAllowlist = []string{"FLUTICS_OIDC_CLIENT_SECRET_TEST"}
	t.Setenv("FLUTICS_OIDC_CLIENT_SECRET_TEST", "rotated-secret")
	doc := parseConfig(t, `
identity:
  oidc:
    issuer: https://idp.test
    client_id: cid
    enabled: true
    client_secret:
      from_env: FLUTICS_OIDC_CLIENT_SECRET_TEST
`)
	if _, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := f.s.GetIdP(ctx, "", true)
	must(t, err)
	if cfg.ClientSecret != "rotated-secret" {
		t.Fatalf("client secret = %q", cfg.ClientSecret)
	}
	// A second apply with the same environment converges: the equal secret is
	// not re-sealed and no change is planned.
	again, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false)
	must(t, err)
	if len(again.Changes) != 0 {
		t.Fatalf("second apply drifted: %+v", again.Changes)
	}
	// A rotated variable is a change.
	t.Setenv("FLUTICS_OIDC_CLIENT_SECRET_TEST", "rotated-again")
	plan, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, true)
	must(t, err)
	if len(plan.Changes) == 0 {
		t.Fatal("a rotated secret must plan a change")
	}
	// The plaintext never reaches the exported document.
	exp, err := f.s.ExportInstanceConfig(ctx)
	must(t, err)
	if strings.Contains(renderConfig(t, exp.Document), "rotated-secret") {
		t.Fatal("secret value in export")
	}
	os.Unsetenv("FLUTICS_OIDC_CLIENT_SECRET_TEST")
}

func TestInstanceIdentitySecretFromEnvRefusedByDefault(t *testing.T) {
	f := setup(t)
	t.Setenv("FLUTICS_OIDC_CLIENT_SECRET_TEST", "rotated-secret")
	doc := parseConfig(t, `
identity:
  oidc:
    issuer: https://idp.test
    client_id: cid
    enabled: true
    client_secret:
      from_env: FLUTICS_OIDC_CLIENT_SECRET_TEST
`)
	msg := "environment variable FLUTICS_OIDC_CLIENT_SECRET_TEST is not allowed"
	for _, dry := range []bool{false, true} {
		_, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, dry)
		if err == nil || !strings.Contains(err.Error(), msg) {
			t.Fatalf("dry=%v: want refusal, got %v", dry, err)
		}
	}
	_, _, err := f.s.PlanInstanceIdentity(ctx, doc.Identity)
	if err == nil || !strings.Contains(err.Error(), msg) {
		t.Fatalf("plan: %v", err)
	}
}

func TestInstanceIdentitySecretFromEnvRefusedInCellMode(t *testing.T) {
	f := setup(t)
	f.s.Cfg.Cell.Mode = true
	f.s.Cfg.ConfigEnvAllowlist = []string{"FLUTICS_OIDC_CLIENT_SECRET_TEST"}
	doc := parseConfig(t, `
identity:
  oidc:
    client_secret:
      from_env: FLUTICS_OIDC_CLIENT_SECRET_TEST
`)
	_, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false)
	if err == nil || !strings.Contains(err.Error(), "hosted workspaces") {
		t.Fatalf("want hosted refusal, got %v", err)
	}
}

// Two rules that grant the same role are one binding: removing either rule
// keeps the role while the other still selects the person.
func TestIdPRulesOverlappingMappingsKeepRole(t *testing.T) {
	f := setup(t)
	dana, err := f.s.CreateUser(ctx, f.org, "dana@t.test", "dana", "", "local", nil)
	must(t, err)
	both := []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"},
		{Group: "analytics", Workspace: f.wsA.Slug, Role: "Viewer"},
	}
	if _, _, err := f.s.SetIdPGroupMappings(ctx, both); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team", "analytics"}); err != nil {
		t.Fatal(err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("roles = %v", got)
	}
	if _, _, err := f.s.SetIdPGroupMappings(ctx, both[:1]); err != nil {
		t.Fatal(err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("removing one of two rules revoked the shared role: %v", got)
	}
	// The surviving rule is data-team: reporting only data-team changes nothing.
	if _, revoked, err := f.s.SetIdPGroupMembership(ctx, dana.ID, []string{"data-team"}); err != nil || revoked != 0 {
		t.Fatalf("remaining group revoked the role: revoked=%d err=%v", revoked, err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("roles with the surviving rule = %v", got)
	}
	// Leaving the surviving group revokes it.
	if _, revoked, err := f.s.SetIdPGroupMembership(ctx, dana.ID, nil); err != nil || revoked != 1 {
		t.Fatalf("leaving the group revoked=%d err=%v", revoked, err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 0 {
		t.Fatalf("roles after the last group leaves = %v", got)
	}
}

// A platform document with only mappings must not create an empty provider row
// that would shadow a FLUTICS_OIDC_* deployment.
func TestInstanceIdentityMappingsOnlyKeepsEnvProvider(t *testing.T) {
	f := setup(t)
	f.s.Cfg.OIDCIssuer = "https://env.test"
	f.s.Cfg.OIDCClientID = "env-client"
	doc := parseConfig(t, `
identity:
  mappings:
    - group: data-team
      workspace: ws-a
      role: Viewer
`)
	if _, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := f.s.GetIdP(ctx, "", false)
	must(t, err)
	if !cfg.Global || cfg.Issuer != "https://env.test" {
		t.Fatalf("env provider shadowed: %+v", cfg)
	}
	var rows int
	if err := f.s.DB.QueryRow(ctx, `select count(*) from flutics.idp_configs where workspace_id is null`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatal("mappings-only apply wrote an instance provider row")
	}
}

// A document without a mappings key manages the provider only, so a partial
// file cannot wipe the rule list by omission.
func TestInstanceIdentityAbsentMappingsKeepRules(t *testing.T) {
	f := setup(t)
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "data-team", Workspace: f.wsA.Slug, Role: "Viewer"},
	}); err != nil {
		t.Fatal(err)
	}
	doc := parseConfig(t, `
identity:
  oidc:
    issuer: https://idp.test
    client_id: cid
    enabled: true
`)
	if _, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, doc, false); err != nil {
		t.Fatal(err)
	}
	maps, err := f.s.ListIdPGroupMappings(ctx)
	must(t, err)
	if len(maps) != 1 {
		t.Fatalf("absent mappings wiped the rules: %+v", maps)
	}
	// An explicit empty list is how you remove them.
	if _, err := f.s.ApplyInstanceIdentity(ctx, f.owner.ID, parseConfig(t, "identity:\n  mappings: []\n"), false); err != nil {
		t.Fatal(err)
	}
	maps, err = f.s.ListIdPGroupMappings(ctx)
	must(t, err)
	if len(maps) != 0 {
		t.Fatalf("explicit empty mappings kept rules: %+v", maps)
	}
}

// SCIM membership drives the same rules: a group's member list decides who the
// rule covers, and removing a member revokes what the group granted.
func TestSCIMGroupMembershipDrivesRules(t *testing.T) {
	f := setup(t)
	if _, _, err := f.s.SetIdPGroupMappings(ctx, []configfile.IdPMapping{
		{Group: "eng", Workspace: f.wsA.Slug, Role: "Viewer"},
	}); err != nil {
		t.Fatal(err)
	}
	dana, err := f.s.CreateUser(ctx, f.org, "dana@t.test", "dana", "", "local", nil)
	must(t, err)
	if _, _, err := f.s.SetSCIMGroupMembers(ctx, "eng", []string{dana.ID}); err != nil {
		t.Fatal(err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("roles = %v", got)
	}
	if _, revoked, err := f.s.SetSCIMGroupMembers(ctx, "eng", nil); err != nil || revoked != 1 {
		t.Fatalf("revoked=%d err=%v", revoked, err)
	}
	if got := userRoleNames(t, f, f.wsA, dana.ID); len(got) != 0 {
		t.Fatalf("roles after depush = %v", got)
	}
}
