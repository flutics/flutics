package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/flutics/flutics/internal/core"
)

func TestHTTPRemoveLastOwnerReturns409(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	for _, id := range []string{"admin", "builder", "member", "viewer"} {
		if st := owner.do("DELETE", "/api/v1/workspaces/ws-a/users/"+e.users[id].ID, nil, nil); st != 200 {
			t.Fatalf("remove %s: %d", id, st)
		}
	}
	if st := owner.do("DELETE", "/api/v1/workspaces/ws-a/users/"+e.users["owner"].ID, nil, nil); st != 400 {
		t.Fatalf("remove self: %d want 400", st)
	}
	// Sole owner left; demote via roles is still blocked.
	memberRole := e.svc.BuiltinRoleID(ctx, "Member")
	if st := owner.do("PUT", "/api/v1/workspaces/ws-a/users/"+e.users["owner"].ID+"/roles",
		map[string]any{"roles": []string{memberRole}}, nil); st != 409 {
		t.Fatalf("demote sole owner: %d", st)
	}
}

func TestHTTPDemoteLastOwnerReturns409(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	memberRole := e.svc.BuiltinRoleID(ctx, "Member")
	if st := owner.do("PUT", "/api/v1/workspaces/ws-a/users/"+e.users["owner"].ID+"/roles",
		map[string]any{"roles": []string{memberRole}}, nil); st != 409 {
		t.Fatalf("demote sole owner: %d", st)
	}
}

func TestHTTPSuspendLastOwnerReturns409(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	if st := admin.do("PATCH", "/api/v1/workspaces/ws-a/users/"+e.users["owner"].ID,
		map[string]any{"status": "suspended"}, nil); st != 409 {
		t.Fatalf("suspend sole owner: %d", st)
	}
}

func TestConcurrentHTTPRemoveBothOwners(t *testing.T) {
	e := setup(t)
	u2, err := e.svc.CreateUser(ctx, e.org, "coowner@t.test", "coowner", pw, "local", nil)
	must(t, err)
	must(t, e.svc.AddMember(ctx, e.wsA.ID, u2.ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", u2.ID, []string{e.svc.BuiltinRoleID(ctx, "Owner")}))
	ownerClient := e.login("owner")
	coClient := e.login("coowner@t.test")

	start := make(chan struct{})
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		statuses <- ownerClient.do("DELETE", "/api/v1/workspaces/ws-a/users/"+u2.ID, nil, nil)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		statuses <- coClient.do("DELETE", "/api/v1/workspaces/ws-a/users/"+e.users["owner"].ID, nil, nil)
	}()
	close(start)
	wg.Wait()
	close(statuses)

	got := map[int]int{}
	for st := range statuses {
		got[st]++
	}
	// 404 when the losing request arrives after its caller was already removed.
	if got[200] != 1 || got[409]+got[404] != 1 {
		t.Fatalf("concurrent owner removals: %v want one 200 and one 409 or 404", got)
	}
	var owners int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.role_bindings where workspace_id = $1 and subject_type = 'user' and role_id = $2`,
		e.wsA.ID, e.svc.BuiltinRoleID(ctx, "Owner")).Scan(&owners))
	if owners != 1 {
		t.Fatalf("owners left: %d want 1", owners)
	}
}

func oauthTokenPairForWS(t *testing.T, e *env, c *client, cid, wsID, scope string) (string, string) {
	t.Helper()
	code := oauthAuthCodeForWS(t, e, c, cid, wsID, scope)
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {cid}, "code": {code},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {testPKCEVerifier}}
	resp := e.anon().req("POST", "/oauth/token", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var tok map[string]any
	json.NewDecoder(resp.Body).Decode(&tok)
	resp.Body.Close()
	if tok["access_token"] == nil {
		t.Fatalf("token exchange failed: %d", resp.StatusCode)
	}
	return tok["access_token"].(string), tok["refresh_token"].(string)
}

func oauthAuthCodeForWS(t *testing.T, e *env, c *client, cid, wsID, scope string) string {
	t.Helper()
	ch := pkceChallenge(testPKCEVerifier)
	qs := url.Values{"response_type": {"code"}, "client_id": {cid}, "redirect_uri": {"http://localhost:9999/cb"},
		"code_challenge": {ch}, "code_challenge_method": {"S256"}, "scope": {scope}}.Encode()
	var redir map[string]string
	if st := c.do("POST", "/api/v1/oauth/consent?"+qs, map[string]any{"action": "allow", "workspace_id": wsID}, &redir); st != 200 {
		t.Fatalf("consent: %d", st)
	}
	u, _ := url.Parse(redir["redirect"])
	return u.Query().Get("code")
}

func TestRemovedMemberTokensRejected(t *testing.T) {
	e := setup(t)
	target := e.users["member"]
	must(t, e.svc.AddMember(ctx, e.wsB.ID, target.ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", target.ID, []string{e.svc.BuiltinRoleID(ctx, "Member")}))

	c := e.login("member")
	sess := c
	pat, _, err := e.svc.CreateAPIToken(ctx, target.ID, e.wsB.ID, "removal", []string{"apps:read"}, 0)
	must(t, err)
	patClient := e.anon()
	patClient.bearer = pat
	cid := registerTestClient(t, e)
	access, _ := oauthTokenPairForWS(t, e, c, cid, e.wsB.ID, "apps:read")

	must(t, e.svc.RemoveMember(ctx, e.wsB.ID, target.ID))

	if st := sess.do("GET", "/api/v1/workspaces/ws-b", nil, nil); st != 403 && st != 404 {
		t.Fatalf("session after removal: %d", st)
	}
	if st := patClient.do("GET", "/api/v1/workspaces/ws-b", nil, nil); st != 401 && st != 403 && st != 404 {
		t.Fatalf("PAT after removal: %d", st)
	}
	resp := e.anon().req("GET", "/api/v1/workspaces/ws-b", nil, "Bearer "+access)
	resp.Body.Close()
	if resp.StatusCode != 403 && resp.StatusCode != 401 {
		t.Fatalf("oauth access after removal: %d", resp.StatusCode)
	}
	// OAuth grants are user-scoped (not workspace-scoped); removal revokes workspace PATs only.
	if st := c.do("POST", "/api/v1/me/tokens", map[string]any{"name": "x", "workspace": "ws-b", "scopes": []string{"apps:read"}}, nil); st != 403 && st != 404 {
		t.Fatalf("new workspace token after removal: %d", st)
	}

	must(t, e.svc.AddMember(ctx, e.wsB.ID, target.ID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsB.ID, "user", target.ID, []string{e.svc.BuiltinRoleID(ctx, "Member")}))
	if _, err := e.svc.APITokenByRaw(ctx, pat); err == nil {
		t.Fatal("old PAT valid after re-add")
	}

	c2 := e.login("member")
	var newTok struct{ Token string }
	if st := c2.do("POST", "/api/v1/me/tokens", map[string]any{"name": "new", "workspace": "ws-b", "scopes": []string{"apps:read"}}, &newTok); st != 201 {
		t.Fatalf("new token after re-add: %d", st)
	}
}

func TestUserRolesAndRemoveAuditMeta(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	target := e.users["member"]
	adminRole := e.svc.BuiltinRoleID(ctx, "Admin")

	if st := owner.do("PUT", "/api/v1/workspaces/ws-a/users/"+target.ID+"/roles",
		map[string]any{"roles": []string{adminRole}}, nil); st != 200 {
		t.Fatalf("set roles: %d", st)
	}
	if st := owner.do("DELETE", "/api/v1/workspaces/ws-a/users/"+target.ID, nil, nil); st != 200 {
		t.Fatalf("remove: %d", st)
	}

	list, _, err := e.svc.ListAudit(ctx, core.AuditFilter{WorkspaceID: e.wsA.ID, Limit: 50})
	must(t, err)
	var sawRoles, sawRemove bool
	for _, ev := range list {
		if ev.Action == "user.roles" && ev.TargetID == target.Email {
			sawRoles = true
			if ev.Meta["from"] == nil || ev.Meta["to"] == nil {
				t.Fatalf("user.roles meta: %v", ev.Meta)
			}
			b, _ := json.Marshal(ev.Meta)
			if strings.Contains(string(b), "flt_pat_") || strings.Contains(string(b), "password") {
				t.Fatal("audit leaked secret-like data")
			}
		}
		if ev.Action == "user.remove" && ev.TargetID == target.Email {
			sawRemove = true
			if ev.Meta["roles_before"] == nil || ev.Meta["groups_before"] == nil {
				t.Fatalf("user.remove meta: %v", ev.Meta)
			}
		}
	}
	if !sawRoles || !sawRemove {
		t.Fatalf("audit events: roles=%v remove=%v", sawRoles, sawRemove)
	}
}
