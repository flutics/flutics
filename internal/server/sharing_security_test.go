package server

import (
	"testing"

	"github.com/flutics/flutics/internal/org"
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
	must(t, e.svc.DB.QueryRow(ctx, `select id from flutics.apps where slug = 'fixture-crm' and workspace_id = $1`, e.wsA.ID).Scan(&appID))

	// No share yet: workspace and catalog are invisible.
	if st := outsider.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("pre-share catalog: %d (want 404)", st)
	}
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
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
		"/api/v1/w/ws-a/apps",
		"/api/v1/w/ws-a/apps/fixture-crm",
		"/api/v1/workspaces/ws-a/users",
		"/api/v1/workspaces/ws-a/folders",
		"/api/v1/workspaces/ws-a/sharing-settings",
	} {
		if st := outsider.do("GET", p, nil, nil); st != 404 {
			t.Fatalf("%s for shared principal: %d (want 404)", p, st)
		}
	}
	// Management verbs are not on the allowlist.
	if st := outsider.do("DELETE", "/api/v1/w/ws-a/apps/fixture-crm", nil, nil); st != 404 {
		t.Fatalf("shared delete app: %d (want 404)", st)
	}
	if st := outsider.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "X"}, nil); st != 404 {
		t.Fatalf("shared create folder: %d (want 404)", st)
	}
	// A workspace member without apps:update gets 403 on management (not 404).
	if st := viewer.do("DELETE", "/api/v1/w/ws-a/apps/fixture-crm", nil, nil); st != 403 {
		t.Fatalf("viewer delete app: %d (want 403)", st)
	}

	// Viewer share: app token + read-only query on the app surface.
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 || tok.Token == "" {
		t.Fatalf("shared token: %d", st)
	}
	var qres map[string]any
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/queries/list_deals",
		map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("shared viewer query: %d", st)
	}
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/actions/create_company",
		map[string]any{"args": map[string]any{"name": "Acme"}}, nil); st != 403 {
		t.Fatalf("shared viewer action: %d (want 403)", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("shared app-token query: %d", st)
	}
}

func TestShareRevocationNextRequest(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}
	var tok struct {
		Token string `json:"token"`
		AppID string `json:"app_id"`
	}
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/token", nil, &tok); st != 200 {
		t.Fatalf("token: %d", st)
	}
	rt := e.anon()
	rt.bearer = tok.Token
	var qres map[string]any
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{"args": map[string]any{}}, &qres); st != 200 {
		t.Fatalf("pre-revoke token query: %d", st)
	}
	var shareID string
	must(t, e.svc.DB.QueryRow(ctx, `select id from flutics.shares where subject_type = 'user' and subject_id = $1`, e.users["outsider"].ID).Scan(&shareID))
	if st := admin.do("DELETE", "/api/v1/w/ws-a/apps/fixture-crm/shares/"+shareID, nil, nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	// Session path: share is gone on the very next request (404 app surface).
	if st := outsider.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/queries/list_deals",
		map[string]any{"args": map[string]any{}}, &qres); st != 404 {
		t.Fatalf("session query after revoke: %d (want 404)", st)
	}
	// A3/A4: the already-issued 5-minute app token is dead because the epoch moved.
	if st := rt.do("POST", scopedAppAPI("ws-a", "fixture-crm", "/queries/list_deals"), map[string]any{"args": map[string]any{}}, &qres); st != 401 {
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
	if st := admin.do("PUT", "/api/v1/w/ws-a/apps/fixture-crm/folder", map[string]any{"folder_id": f.ID}, nil); st != 200 {
		t.Fatalf("move app: %d", st)
	}
	var shared []map[string]any
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("move granted access: %d %v", st, shared)
	}
	if st := outsider.do("GET", "/api/v1/w/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("move exposed catalog: %d", st)
	}
}

func TestPublicShareGatedBySetting(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	// sharing disabled by default
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "public"}, nil); st != 403 {
		t.Fatalf("public share while disabled: %d (want 403)", st)
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sharing-settings", map[string]any{"sharing_enabled": true}, nil); st != 200 {
		t.Fatalf("enable sharing: %d", st)
	}
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "public"}, nil); st != 200 {
		t.Fatalf("public share while enabled: %d", st)
	}
}

func TestGroupShareStaysInSharingWorkspace(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	// A group in the recipient's workspace cannot be used to reach ws-a.
	var bGroup string
	must(t, e.svc.DB.QueryRow(ctx, `insert into flutics.groups (workspace_id, name, slug) values ($1, 'Remote', 'remote') returning id`, e.wsB.ID).Scan(&bGroup))
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "group", "subject_id": bGroup}, nil); st != 404 {
		t.Fatalf("cross-workspace group share: %d (want 404)", st)
	}
	// A group of the sharing workspace is valid and reaches only its members.
	var aGroup string
	must(t, e.svc.DB.QueryRow(ctx, `insert into flutics.groups (workspace_id, name, slug) values ($1, 'Sales', 'sales') returning id`, e.wsA.ID).Scan(&aGroup))
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "group", "subject_id": aGroup}, nil); st != 200 {
		t.Fatalf("local group share: %d", st)
	}
	outsider := e.login("outsider")
	var shared []map[string]any
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("non-member got group share: %d %v", st, shared)
	}
}

func TestCrossOrgShareRefused(t *testing.T) {
	e := setup(t)
	ctxA := org.WithContext(ctx, org.DefaultID)
	otherOrg, _ := org.ParseID("00000000-0000-0000-0000-00000000c0de")
	_, err := e.svc.DB.Exec(ctxA, `insert into flutics.orgs (id, slug, name, status) values ($1,'other-co','Other Co','active') on conflict do nothing`, otherOrg.String())
	must(t, err)
	ctxO := org.WithContext(ctx, otherOrg)
	other, err := e.svc.CreateUser(ctxO, otherOrg.String(), "otherco@t.test", "otherco", pw, "local", nil)
	must(t, err)
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": other.ID}, nil); st != 400 && st != 404 {
		t.Fatalf("cross-org user share: %d (want 400 or 404)", st)
	}
	var otherWSID string
	must(t, e.svc.DB.QueryRow(ctxO, `insert into flutics.workspaces (org_id, slug, name) values ($1,'other-ws','Other WS') returning id::text`, otherOrg.String()).Scan(&otherWSID))
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "workspace", "subject_id": otherWSID}, nil); st != 400 && st != 404 {
		t.Fatalf("cross-org workspace share: %d (want 400 or 404)", st)
	}
}

func TestUserShareAuditBothWorkspaces(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}
	var home, inbound int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from flutics.audit_events where workspace_id = $1 and action = 'app.share'`, e.wsA.ID).Scan(&home))
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from flutics.audit_events where workspace_id = $1 and action = 'app.share.inbound'`, e.wsB.ID).Scan(&inbound))
	if home == 0 || inbound == 0 {
		t.Fatalf("user share audit: home=%d inbound=%d (both required)", home, inbound)
	}
}
