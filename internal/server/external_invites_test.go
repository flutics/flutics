package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
)

func TestExternalInvitesListAndRevoke(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, raw, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "pending@t.test", "Pending", "", e.users["admin"].ID, []string{app.ID})
	must(t, err)
	_, err = e.svc.DB.Exec(ctx, `update flutics.external_invites set expires_at = now() - interval '1 hour' where email = 'pending@t.test'`)
	must(t, err)
	_, _, err = e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "fresh@t.test", "Fresh", "", e.users["admin"].ID, nil)
	must(t, err)

	admin := e.login("admin")
	var list []map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/external-invites", nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list) != 2 {
		t.Fatalf("list len: %d", len(list))
	}
	rawJSON, _ := json.Marshal(list)
	if strings.Contains(string(rawJSON), "token") || strings.Contains(string(rawJSON), "hash") {
		t.Fatalf("list leaked secret fields: %s", rawJSON)
	}
	var inviteID string
	for _, row := range list {
		if row["email"] == "pending@t.test" {
			inviteID, _ = row["id"].(string)
		}
	}
	if inviteID == "" {
		t.Fatal("missing pending invite id")
	}

	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+inviteID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	if st := e.anon().do("POST", "/api/v1/auth/accept-invite", map[string]string{"token": raw}, nil); st != 400 {
		t.Fatalf("accept after revoke: want 400, got %d", st)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where email = 'pending@t.test'`).Scan(&n))
	if n != 0 {
		t.Fatalf("user still exists: %d", n)
	}
	_, _, err = e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "pending@t.test", "Again", "", e.users["admin"].ID, nil)
	must(t, err)

	var auditN int
	var meta string
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int, coalesce(max(details::text), '') from flutics.audit_events
		where action = 'external.invite_revoke' and target_id = 'pending@t.test'`).Scan(&auditN, &meta))
	if auditN != 1 {
		t.Fatalf("audit rows: %d", auditN)
	}
	if !strings.Contains(meta, "user_removed") {
		t.Fatalf("audit meta: %s", meta)
	}
}

func TestExternalInvitesAcceptedAndSignedInNotListed(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	app, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	_, raw, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "accept@t.test", "Accept", "", e.users["admin"].ID, []string{app.ID})
	must(t, err)
	var acceptedID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.external_invites where email = 'accept@t.test'`).Scan(&acceptedID))

	_, _, err = e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "signed@t.test", "Signed", "password-123", e.users["admin"].ID, nil)
	must(t, err)
	ext := e.anon()
	ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "signed@t.test", "password": "password-123"}, nil)

	admin := e.login("admin")
	if st := e.anon().do("POST", "/api/v1/auth/accept-invite", map[string]string{"token": raw, "password": "pw-123-abc"}, nil); st != 200 {
		t.Fatalf("accept: %d", st)
	}
	var list []map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/external-invites", nil, &list); st != 200 {
		t.Fatalf("list: %d", st)
	}
	if len(list) != 0 {
		t.Fatalf("want empty list, got %d", len(list))
	}
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+acceptedID, nil, nil); st != 404 {
		t.Fatalf("revoke accepted: want 404, got %d", st)
	}
}

func TestExternalInviteRevokeClearsThisWorkspaceWhenPreserved(t *testing.T) {
	e := setup(t)
	publishPublicForm(t, e, fixturePublicFormYAML)
	appA, _ := e.svc.FindAppInWorkspace(ctx, core.WorkspaceID(e.wsA.ID), "fixture-public-form")
	u, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "preserved@t.test", "Preserved", "", e.users["admin"].ID, []string{appA.ID})
	must(t, err)
	var inviteID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.external_invites where email = 'preserved@t.test'`).Scan(&inviteID))
	must(t, e.svc.AddExternalMember(ctx, e.wsB.ID, u.ID))

	admin := e.login("admin")
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+inviteID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where id = $1`, u.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("user removed unexpectedly")
	}
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.workspace_external_members where workspace_id = $1 and user_id = $2`, e.wsA.ID, u.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("ws-a external membership left: %d", n)
	}
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.workspace_external_members where workspace_id = $1 and user_id = $2`, e.wsB.ID, u.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("ws-b external membership gone: %d", n)
	}
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.app_audience_members m join flutics.apps a on a.id = m.app_id
		where a.workspace_id = $1 and m.subject_type = 'user' and m.subject_id = $2`, e.wsA.ID, u.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("ws-a app grant left: %d", n)
	}
}

func TestExternalInviteAcceptAfterSignInFails(t *testing.T) {
	e := setup(t)
	_, raw, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "logged@t.test", "Logged", "password-123", e.users["admin"].ID, nil)
	must(t, err)
	ext := e.anon()
	ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "logged@t.test", "password": "password-123"}, nil)
	if st := ext.do("POST", "/api/v1/auth/accept-invite", map[string]string{"token": raw}, nil); st != 400 {
		t.Fatalf("accept after sign-in: want 400, got %d", st)
	}
}

func TestExternalInviteRevokeDeletesUserShares(t *testing.T) {
	e := setup(t)
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	u, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "shared-inv@t.test", "Shared", "", e.users["admin"].ID, nil)
	must(t, err)
	var inviteID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.external_invites where email = 'shared-inv@t.test'`).Scan(&inviteID))
	admin := e.login("admin")
	if st := admin.do("POST", "/api/v1/w/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": u.ID}, nil); st != 200 {
		t.Fatalf("grant share: %d", st)
	}
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+inviteID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where id = $1`, u.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("user still exists: %d", n)
	}
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.shares where subject_type = 'user' and subject_id = $1`, u.ID).Scan(&n))
	if n != 0 {
		t.Fatalf("shares left: %d", n)
	}
}

func TestExternalInviteRevokeKeepsWorkspaceMember(t *testing.T) {
	e := setup(t)
	u, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "dual@t.test", "Dual", "", e.users["admin"].ID, nil)
	must(t, err)
	var inviteID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.external_invites where email = 'dual@t.test'`).Scan(&inviteID))
	must(t, e.svc.AddMember(ctx, e.wsA.ID, u.ID, "local"))

	admin := e.login("admin")
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+inviteID, nil, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where id = $1`, u.ID).Scan(&n))
	if n != 1 {
		t.Fatalf("user removed unexpectedly")
	}
}

func TestExternalInvitesAuthzAndScope(t *testing.T) {
	e := setup(t)
	_, _, err := e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "scope@t.test", "Scope", "", e.users["admin"].ID, nil)
	must(t, err)
	var inviteID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.external_invites where email = 'scope@t.test'`).Scan(&inviteID))

	viewer := e.login("viewer")
	if st := viewer.do("GET", "/api/v1/workspaces/ws-a/external-invites", nil, nil); st != 403 {
		t.Fatalf("viewer list: want 403, got %d", st)
	}
	if st := viewer.do("DELETE", "/api/v1/workspaces/ws-a/external-invites/"+inviteID, nil, nil); st != 403 {
		t.Fatalf("viewer revoke: want 403, got %d", st)
	}

	_, _, err = e.svc.CreateExternalUser(ctx, e.org, e.wsA.ID, "extonly@t.test", "Ext", "password-123", e.users["admin"].ID, nil)
	must(t, err)
	ext := e.anon()
	var loginOut struct {
		CSRF string `json:"csrf_token"`
	}
	ext.do("POST", "/api/v1/auth/login", map[string]string{"email": "extonly@t.test", "password": "password-123"}, &loginOut)
	ext.csrf = loginOut.CSRF
	if st := ext.do("GET", "/api/v1/workspaces/ws-a/external-invites", nil, nil); st != 403 {
		t.Fatalf("external list: want 403, got %d", st)
	}

	adminB := e.login("outsider")
	if st := adminB.do("DELETE", "/api/v1/workspaces/ws-b/external-invites/"+inviteID, nil, nil); st != 404 {
		t.Fatalf("other workspace revoke: want 404, got %d", st)
	}
	if st := adminB.do("DELETE", "/api/v1/workspaces/ws-b/external-invites/not-a-uuid", nil, nil); st != 400 {
		t.Fatalf("bad id: want 400, got %d", st)
	}
}
