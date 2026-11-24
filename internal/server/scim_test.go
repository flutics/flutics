package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

func (e *env) scim(tok, method, path string, body any, out any) int {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r, _ := http.NewRequest(method, e.srv.URL+"/scim/v2"+path, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Content-Type", "application/scim+json")
	resp, err := http.DefaultClient.Do(r)
	must(e.t, err)
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func TestCreateSCIMTokenInvalidBody(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", map[string]any{"expires_in_days": "ninety"}, nil); st != 400 {
		t.Fatalf("non-integer expires_in_days: want 400, got %d", st)
	}
}

func TestSCIMBasics(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	var tk struct{ Token string }
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &tk); st != 201 {
		t.Fatalf("scim token: %d", st)
	}
	if st := e.scim("flt_scim_wrong", "GET", "/Users", nil, nil); st != 401 {
		t.Fatalf("bad token: want 401, got %d", st)
	}
	if st := e.scim(tk.Token, "GET", "/ServiceProviderConfig", nil, nil); st != 200 {
		t.Fatalf("spc: %d", st)
	}
	var u map[string]any
	st := e.scim(tk.Token, "POST", "/Users", map[string]any{
		"schemas": []string{scimUser}, "userName": "dana@t.test", "externalId": "ext-dana",
		"name": map[string]string{"givenName": "Dana", "familyName": "Scully"}, "emails": []map[string]any{{"value": "dana@t.test", "primary": true}}, "active": true,
	}, &u)
	if st != 201 || u["userName"] != "dana@t.test" || u["displayName"] != "Dana Scully" {
		t.Fatalf("create user: %d %v", st, u)
	}
	uid := u["id"].(string)
	if st := e.scim(tk.Token, "POST", "/Users", map[string]any{"userName": "dana@t.test"}, nil); st != 409 {
		t.Fatalf("duplicate: want 409, got %d", st)
	}
	var list map[string]any
	if st := e.scim(tk.Token, "GET", `/Users?filter=userName+eq+"dana@t.test"`, nil, &list); st != 200 || list["totalResults"].(float64) != 1 {
		t.Fatalf("filter: %d %v", st, list)
	}
	// Groups map to Flutics groups with read-only membership in the UI.
	var g map[string]any
	if st := e.scim(tk.Token, "POST", "/Groups", map[string]any{"displayName": "Field Sales", "externalId": "g-1", "members": []map[string]string{{"value": uid}}}, &g); st != 201 {
		t.Fatalf("create group: %d %v", st, g)
	}
	gid := g["id"].(string)
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/groups/"+gid+"/members", map[string]any{"members": []string{}}, nil); st != 409 {
		t.Fatalf("SCIM group membership edit in UI: want 409, got %d", st)
	}
	// Admins can still bind roles to SCIM groups.
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/groups/"+gid+"/roles", map[string]any{"roles": []string{e.svc.BuiltinRoleID(ctx, "Builder")}}, nil); st != 200 {
		t.Fatalf("bind role to SCIM group: %d", st)
	}
	perms, _ := e.svc.ListUserWorkspaces(ctx, uid)
	hasCreate := false
	for _, w := range perms {
		for _, p := range w.Perms {
			if w.Slug == "ws-a" && p == "apps:create" {
				hasCreate = true
			}
		}
	}
	if !hasCreate {
		t.Fatal("SCIM group role binding should grant apps:create")
	}
	// Entra-style PATCH: remove member, deactivate user.
	if st := e.scim(tk.Token, "PATCH", "/Groups/"+gid, map[string]any{"schemas": []string{scimPatch},
		"Operations": []map[string]any{{"op": "remove", "path": `members[value eq "` + uid + `"]`}}}, &g); st != 200 || len(g["members"].([]any)) != 0 {
		t.Fatalf("patch group: %d %v", st, g)
	}
	must(t, e.svc.SetPassword(ctx, uid, pw))
	dana := e.login("dana")
	if st := e.scim(tk.Token, "PATCH", "/Users/"+uid, map[string]any{"schemas": []string{scimPatch},
		"Operations": []map[string]any{{"op": "Replace", "path": "active", "value": "False"}}}, &u); st != 200 || u["active"] != false {
		t.Fatalf("deactivate: %d %v", st, u)
	}
	if st := dana.do("GET", "/api/v1/me", nil, nil); st != 401 {
		t.Fatalf("deactivated user's session must be revoked, got %d", st)
	}
	// Tokens are workspace-scoped: the WS A token can't see WS B users.
	if st := e.scim(tk.Token, "GET", "/Users/"+e.users["outsider"].ID, nil, nil); st != 404 {
		t.Fatalf("cross-workspace user: want 404, got %d", st)
	}
	if st := e.scim(tk.Token, "DELETE", "/Users/"+uid, nil, nil); st != 204 {
		t.Fatalf("delete: %d", st)
	}
}
