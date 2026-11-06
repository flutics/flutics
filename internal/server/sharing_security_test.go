package server

import (
	"testing"
)

// Spec §8 non-negotiable tests: shared-principal route allowlist, operate vs
// manage, revocation on the next request, and move-grants-nothing.

func TestSharedPrincipalRouteAllowlist(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	viewer := e.login("viewer")

	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	var appID string
	must(t, e.svc.DB.QueryRow(ctx, `select id from meadow.apps where slug = 'fixture-crm' and workspace_id = $1`, e.wsA.ID).Scan(&appID))

	// No share yet: workspace and catalog are invisible.
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("pre-share catalog: %d (want 404)", st)
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}

	// Share-only principal may load minimal workspace metadata for the shell.
	var ws map[string]any
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a", nil, &ws); st != 200 {
		t.Fatalf("shared principal workspace: %d", st)
	}
	if n := len(ws["permissions"].([]any)); n != 0 {
		t.Fatalf("share must not become workspace perms: %v", ws["permissions"])
	}
	if ws["members"].(float64) != 0 || ws["apps"].(float64) != 0 {
		t.Fatalf("shared workspace view leaks counts: %v", ws)
	}

	// Catalog, manifest detail, members, folders and settings remain 404.
	for _, p := range []string{
		"/api/v1/workspaces/ws-a/apps",
		"/api/v1/workspaces/ws-a/apps/fixture-crm",
		"/api/v1/workspaces/ws-a/users",
		"/api/v1/workspaces/ws-a/folders",
		"/api/v1/workspaces/ws-a/sharing-settings",
	} {
		if st := outsider.do("GET", p, nil, nil); st != 404 {
			t.Fatalf("%s for shared principal: %d (want 404)", p, st)
		}
	}
	// Management verbs are not on the allowlist.
	if st := outsider.do("DELETE", "/api/v1/workspaces/ws-a/apps/fixture-crm", nil, nil); st != 404 {
		t.Fatalf("shared delete app: %d (want 404)", st)
	}
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "X"}, nil); st != 404 {
		t.Fatalf("shared create folder: %d (want 404)", st)
	}
	// A workspace member without apps:update gets 403 on management (not 404).
	if st := viewer.do("DELETE", "/api/v1/workspaces/ws-a/apps/fixture-crm", nil, nil); st != 403 {
		t.Fatalf("viewer delete app: %d (want 403)", st)
	}

	// Operate: app token + query on the app surface.
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 || tok.Token == "" {
		t.Fatalf("shared token: %d", st)
	}
	var qres map[string]any
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/queries/list_deals",
		map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("shared operate query: %d", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	if st := rt.do("POST", "/api/v1/rt/apps/"+tok.AppID+"/queries/list_deals", map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("shared app-token query: %d", st)
	}
}

func TestShareRevocationNextRequest(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	var qres map[string]any
	if st := rt.do("POST", "/api/v1/rt/apps/"+tok.AppID+"/queries/list_deals", map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("pre-revoke token query: %d", st)
	}
	var shareID string
	must(t, e.svc.DB.QueryRow(ctx, `select id from meadow.shares where subject_type = 'user' and subject_id = $1`, e.users["outsider"].ID).Scan(&shareID))
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares/"+shareID, nil, nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	// Session path: share is gone on the very next request (404 app surface).
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/queries/list_deals",
		map[string]any{"args": map[string]any{}}, &qres); st != 404 {
		t.Fatalf("session query after revoke: %d (want 404)", st)
	}
	// A3/A4: the already-issued 5-minute app token is dead because the epoch moved.
	if st := rt.do("POST", "/api/v1/rt/apps/"+tok.AppID+"/queries/list_deals", map[string]any{"args": map[string]any{}}, &qres); st != 401 {
		t.Fatalf("app token after revoke: %d (want 401 revoked)", st)
	}
}

func TestMoveGrantsNothing(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	var f struct{ ID string }
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "Sales"}, &f); st != 200 {
		t.Fatalf("create folder: %d", st)
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/apps/fixture-crm/folder", map[string]any{"folder_id": f.ID}, nil); st != 200 {
		t.Fatalf("move app: %d", st)
	}
	var shared []map[string]any
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("move granted access: %d %v", st, shared)
	}
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("move exposed catalog: %d", st)
	}
}

func TestPublicShareGatedBySetting(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	// sharing disabled by default
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "public"}, nil); st != 403 {
		t.Fatalf("public share while disabled: %d (want 403)", st)
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sharing-settings", map[string]any{"sharing_enabled": true}, nil); st != 200 {
		t.Fatalf("enable sharing: %d", st)
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "public"}, nil); st != 200 {
		t.Fatalf("public share while enabled: %d", st)
	}
}

func TestGroupShareStaysInSharingWorkspace(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	// A group in the recipient's workspace cannot be used to reach ws-a.
	var bGroup string
	must(t, e.svc.DB.QueryRow(ctx, `insert into meadow.groups (workspace_id, name, slug) values ($1, 'Remote', 'remote') returning id`, e.wsB.ID).Scan(&bGroup))
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "group", "subject_id": bGroup}, nil); st != 404 {
		t.Fatalf("cross-workspace group share: %d (want 404)", st)
	}
	// A group of the sharing workspace is valid and reaches only its members.
	var aGroup string
	must(t, e.svc.DB.QueryRow(ctx, `insert into meadow.groups (workspace_id, name, slug) values ($1, 'Sales', 'sales') returning id`, e.wsA.ID).Scan(&aGroup))
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "group", "subject_id": aGroup}, nil); st != 200 {
		t.Fatalf("local group share: %d", st)
	}
	outsider := e.login("outsider")
	var shared []map[string]any
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("non-member got group share: %d %v", st, shared)
	}
}
