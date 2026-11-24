package server

import (
	"strings"
	"testing"
)

func adminRoleIDs(t *testing.T, e *env, wsID, userID string) []string {
	t.Helper()
	rows, err := e.svc.DB.Query(ctx, `select r.name from flutics.role_bindings rb join flutics.roles r on r.id = rb.role_id
		where rb.workspace_id = $1 and rb.subject_type = 'user' and rb.subject_id = $2 order by r.name`, wsID, userID)
	must(t, err)
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		names = append(names, n)
	}
	return names
}

func userByEmail(t *testing.T, e *env, email string) string {
	t.Helper()
	u, err := e.svc.FindUserByEmail(ctx, email)
	must(t, err)
	return u.ID
}

// Only an instance administrator may read or change the one provider that
// serves every workspace.
func TestInstanceIdentityRBAC(t *testing.T) {
	e := setup(t)
	owner, admin, outsider := e.login("owner"), e.login("admin"), e.login("outsider")
	cases := []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/api/v1/admin/identity", nil},
		{"PUT", "/api/v1/admin/identity", map[string]any{"mappings": []any{}}},
		{"POST", "/api/v1/admin/identity/reconcile", nil},
		{"GET", "/api/v1/admin/identity/scim-tokens", nil},
		{"POST", "/api/v1/admin/identity/scim-tokens", nil},
		{"DELETE", "/api/v1/admin/identity/scim-tokens/00000000-0000-0000-0000-000000000001", nil},
	}
	for _, tc := range cases {
		if st := outsider.do(tc.method, tc.path, tc.body, nil); st != 403 {
			t.Fatalf("outsider %s %s: want 403, got %d", tc.method, tc.path, st)
		}
		if st := admin.do(tc.method, tc.path, tc.body, nil); st != 403 {
			t.Fatalf("workspace admin %s %s: want 403, got %d", tc.method, tc.path, st)
		}
	}
	if st := owner.do("GET", "/api/v1/admin/identity", nil, nil); st != 200 {
		t.Fatalf("instance admin identity: %d", st)
	}
}

// The instance provider signs people in from /sso/_/login, and the rules turn
// the reported groups into membership and role. Losing the group revokes what
// the rule granted.
func TestInstanceSSOFlowAppliesRules(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	idp.email = "newbie@t.test"
	idp.groups = []string{"engineering"}
	owner := e.login("owner")
	body := map[string]any{
		"oidc": map[string]any{
			"issuer": idp.base, "client_id": idp.clientID, "client_secret": idp.clientSecret,
			"enabled": true, "jit": true, "groups_claim": idp.groupsClaim,
		},
		"mappings": []map[string]string{{"group": "engineering", "workspace": "ws-a", "role": "Viewer"}},
	}
	if st := owner.do("PUT", "/api/v1/admin/identity", body, nil); st != 200 {
		t.Fatalf("put instance identity: %d", st)
	}

	// The sign-in page offers the instance provider once, first.
	var providers struct {
		SSO []map[string]string `json:"sso"`
	}
	if st := e.anon().do("GET", "/api/v1/auth/providers", nil, &providers); st != 200 || len(providers.SSO) == 0 {
		t.Fatalf("providers: %d %+v", st, providers)
	}
	if providers.SSO[0]["url"] != "/sso/_/login" {
		t.Fatalf("instance provider not offered first: %+v", providers.SSO)
	}

	c := e.ssoClient(t)
	resp := e.followSSOLogin(t, c, "_")
	defer resp.Body.Close()
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "/w/ws-a") {
		t.Fatalf("instance callback redirect: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	uid := userByEmail(t, e, idp.email)
	if !e.svc.IsMember(ctx, e.wsA.ID, uid) {
		t.Fatal("rule did not add the membership")
	}
	if got := adminRoleIDs(t, e, e.wsA.ID, uid); len(got) != 1 || got[0] != "Viewer" {
		t.Fatalf("roles = %v", got)
	}

	// The provider stops reporting the group: the grant and the membership go.
	idp.groups = nil
	c2 := e.ssoClient(t)
	resp2 := e.followSSOLogin(t, c2, "_")
	defer resp2.Body.Close()
	if got := adminRoleIDs(t, e, e.wsA.ID, uid); len(got) != 0 {
		t.Fatalf("roles after group removal = %v", got)
	}
	if e.svc.IsMember(ctx, e.wsA.ID, uid) {
		t.Fatal("rule-added membership must be revoked")
	}
}

func TestInstanceSSOJITCannotBypassWorkspaceRules(t *testing.T) {
	e := setup(t)
	idp := newFakeOIDC(t)
	idp.email = "unmapped@t.test"
	idp.groups = nil
	owner := e.login("owner")
	if st := owner.do("PUT", "/api/v1/admin/identity", map[string]any{"oidc": map[string]any{
		"issuer": idp.base, "client_id": idp.clientID, "client_secret": idp.clientSecret,
		"enabled": true, "jit": true, "groups_claim": idp.groupsClaim,
	}}, nil); st != 200 {
		t.Fatalf("put instance identity: %d", st)
	}
	resp := e.followSSOLogin(t, e.ssoClient(t), "ws-b")
	defer resp.Body.Close()
	if resp.StatusCode != 302 || !strings.Contains(resp.Header.Get("Location"), "/login") {
		t.Fatalf("unmapped instance JIT should return to login: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	uid := userByEmail(t, e, idp.email)
	if e.svc.IsMember(ctx, e.wsB.ID, uid) {
		t.Fatal("instance JIT added an unmapped user to a workspace")
	}
}

// An instance SCIM token provisions the whole directory, and the same rules
// apply to the group membership it reports.
func TestInstanceSCIMProvisionsDirectory(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	if st := owner.do("PUT", "/api/v1/admin/identity", map[string]any{
		"mappings": []map[string]string{{"group": "eng", "workspace": "ws-a", "role": "Builder"}},
	}, nil); st != 200 {
		t.Fatalf("put mappings: %d", st)
	}
	var tk struct {
		Token       string `json:"token"`
		ScimBaseURL string `json:"scim_base_url"`
	}
	if st := owner.do("POST", "/api/v1/admin/identity/scim-tokens", nil, &tk); st != 201 || tk.Token == "" {
		t.Fatalf("instance scim token: %d %+v", st, tk)
	}
	ownerID := userByEmail(t, e, "owner@t.test")
	if st := e.scim(tk.Token, "PATCH", "/Users/"+ownerID, map[string]any{"Operations": []map[string]any{{
		"op": "replace", "path": "active", "value": false,
	}}}, nil); st != 409 {
		t.Fatalf("SCIM must not suspend the last active instance admin, got %d", st)
	}
	if st := e.scim(tk.Token, "DELETE", "/Users/"+ownerID, nil, nil); st != 409 {
		t.Fatalf("SCIM must not deprovision the last active instance admin, got %d", st)
	}
	var u map[string]any
	if st := e.scim(tk.Token, "POST", "/Users", map[string]any{
		"schemas": []string{scimUser}, "userName": "dana@t.test", "externalId": "ext-dana",
		"emails": []map[string]any{{"value": "dana@t.test", "primary": true}}, "active": true,
	}, &u); st != 201 {
		t.Fatalf("instance create user: %d %v", st, u)
	}
	uid := u["id"].(string)
	// The directory sees everyone in the org, including people another token made.
	var list map[string]any
	if st := e.scim(tk.Token, "GET", "/Users", nil, &list); st != 200 || list["totalResults"].(float64) < 2 {
		t.Fatalf("instance users: %d %v", st, list)
	}
	var g map[string]any
	if st := e.scim(tk.Token, "POST", "/Groups", map[string]any{
		"displayName": "Engineering", "externalId": "eng", "members": []map[string]string{{"value": uid}},
	}, &g); st != 201 {
		t.Fatalf("instance create group: %d %v", st, g)
	}
	gid := g["id"].(string)
	if got := adminRoleIDs(t, e, e.wsA.ID, uid); len(got) != 1 || got[0] != "Builder" {
		t.Fatalf("roles = %v", got)
	}
	// Removing the member revokes what the group granted.
	if st := e.scim(tk.Token, "PUT", "/Groups/"+gid, map[string]any{"displayName": "Engineering", "externalId": "eng", "members": []any{}}, nil); st != 200 {
		t.Fatalf("instance replace group: %d", st)
	}
	if got := adminRoleIDs(t, e, e.wsA.ID, uid); len(got) != 0 {
		t.Fatalf("roles after member removal = %v", got)
	}
	if st := e.scim(tk.Token, "DELETE", "/Users/"+uid, nil, nil); st != 204 {
		t.Fatalf("instance delete user: %d", st)
	}
	if e.svc.IsMember(ctx, e.wsA.ID, uid) {
		t.Fatal("instance deprovision must remove every membership")
	}
	if got := adminRoleIDs(t, e, e.wsA.ID, uid); len(got) != 0 {
		t.Fatalf("instance deprovision left role bindings: %v", got)
	}
	if st := e.scim(tk.Token, "DELETE", "/Groups/"+gid, nil, nil); st != 204 {
		t.Fatalf("instance delete group: %d", st)
	}
}

// platform.yaml carries the instance identity; plan/diff is a no-op once applied
// and the export never contains the client secret.
func TestInstanceIdentityConfigApplyAndExport(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	yaml := `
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
`
	var plan struct {
		OK      bool             `json:"ok"`
		DryRun  bool             `json:"dry_run"`
		Changes []map[string]any `json:"changes"`
	}
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": yaml, "dry_run": true}, &plan); st != 200 || !plan.DryRun || len(plan.Changes) == 0 {
		t.Fatalf("identity plan: %d %+v", st, plan)
	}
	var first struct {
		Changes []map[string]any `json:"changes"`
	}
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": yaml}, &first); st != 200 || len(first.Changes) == 0 {
		t.Fatalf("identity apply: %d %+v", st, first)
	}
	// A dry run resolves references, so a typo fails before anything is written.
	bad := strings.Replace(yaml, "workspace: ws-a", "workspace: ghost", 1)
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": bad, "dry_run": true}, nil); st != 422 {
		t.Fatalf("unknown workspace in plan: want 422, got %d", st)
	}
	var second struct {
		Changes []map[string]any `json:"changes"`
	}
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": yaml}, &second); st != 200 || len(second.Changes) != 0 {
		t.Fatalf("second apply must be a no-op: %d %+v", st, second.Changes)
	}

	var view struct {
		OIDC struct {
			Issuer    string `json:"issuer"`
			HasSecret bool   `json:"has_secret"`
		} `json:"oidc"`
		Mappings []map[string]string `json:"mappings"`
	}
	if st := owner.do("GET", "/api/v1/admin/identity", nil, &view); st != 200 || view.OIDC.Issuer != "https://idp.test" || len(view.Mappings) != 1 {
		t.Fatalf("identity view: %d %+v", st, view)
	}

	var exp struct {
		YAML     string   `json:"yaml"`
		Warnings []string `json:"warnings"`
	}
	if st := owner.do("GET", "/api/v1/admin/config/export", nil, &exp); st != 200 {
		t.Fatalf("instance export: %d", st)
	}
	if !strings.Contains(exp.YAML, "identity:") || !strings.Contains(exp.YAML, "data-team") {
		t.Fatalf("export missing identity:\n%s", exp.YAML)
	}
	if strings.Contains(exp.YAML, "client_secret:") && !strings.Contains(exp.YAML, "from_env") {
		t.Fatalf("export must reference the environment, not a value:\n%s", exp.YAML)
	}
	// The exported document re-applies as a no-op.
	var round struct {
		Changes []map[string]any `json:"changes"`
	}
	if st := owner.do("POST", "/api/v1/admin/config/apply", map[string]any{"yaml": exp.YAML}, &round); st != 200 || len(round.Changes) != 0 {
		t.Fatalf("export round-trip drifted: %d %+v", st, round.Changes)
	}
}
