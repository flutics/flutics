package server

import (
	"testing"
)

func TestFolderRoutesPerms(t *testing.T) {
	e := setup(t)
	viewer := e.login("viewer")
	member := e.login("member")
	builder := e.login("builder")

	// viewer: read ok, create denied (apps:create missing)
	if st := viewer.do("GET", "/api/v1/workspaces/ws-a/folders", nil, nil); st != 200 {
		t.Fatalf("viewer list folders: %d", st)
	}
	if st := viewer.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "X"}, nil); st != 403 {
		t.Fatalf("viewer create folder: %d", st)
	}
	// member: no apps:create either
	if st := member.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "X"}, nil); st != 403 {
		t.Fatalf("member create folder: %d", st)
	}
	// builder: create ok
	var f struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "Ops"}, &f); st != 200 || f.ID == "" {
		t.Fatalf("builder create folder: %d %+v", st, f)
	}
	// duplicate name -> 409
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "Ops"}, nil); st != 409 {
		t.Fatalf("dup folder: %d", st)
	}
	// rename by another builder-non-owner without admin: patch requires owner/admin
	other := e.login("member")
	_ = other
	if st := viewer.do("PATCH", "/api/v1/workspaces/ws-a/folders/"+f.ID, map[string]any{"name": "Hacked"}, nil); st != 403 {
		t.Fatalf("viewer patch: %d", st)
	}
	// creator can rename
	if st := builder.do("PATCH", "/api/v1/workspaces/ws-a/folders/"+f.ID, map[string]any{"name": "Ops2"}, nil); st != 200 {
		t.Fatalf("builder rename own folder: %d", st)
	}
	// app move into folder (builder has apps:update)
	if st := builder.do("PUT", "/api/v1/workspaces/ws-a/apps/fixture-crm/folder", map[string]any{"folder_id": f.ID}, nil); st != 200 {
		t.Fatalf("move app to folder: %d", st)
	}
	// viewer cannot move
	if st := viewer.do("PUT", "/api/v1/workspaces/ws-a/apps/fixture-crm/folder", map[string]any{"folder_id": nil}, nil); st != 403 {
		t.Fatalf("viewer move app: %d", st)
	}
	// delete non-empty refused (folder holds the app)
	if st := builder.do("DELETE", "/api/v1/workspaces/ws-a/folders/"+f.ID, nil, nil); st != 400 {
		t.Fatalf("delete non-empty folder: %d", st)
	}
	// move app back to root, then delete works
	if st := builder.do("PUT", "/api/v1/workspaces/ws-a/apps/fixture-crm/folder", map[string]any{}, nil); st != 200 {
		t.Fatalf("move app to root: %d", st)
	}
	if st := builder.do("DELETE", "/api/v1/workspaces/ws-a/folders/"+f.ID, nil, nil); st != 200 {
		t.Fatalf("delete empty folder: %d", st)
	}
	// foreign folder id -> 404 (workspace scoping)
	if st := builder.do("GET", "/api/v1/workspaces/ws-b/folders", nil, nil); st != 404 {
		t.Fatalf("builder in ws-b: %d", st)
	}
}

func TestShareRoutesAuthorityAndAudit(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	builder := e.login("builder")
	member := e.login("member")

	// sharing disabled by default: admin cannot grant yet
	var f struct{ ID string }
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "Fin"}, &f); st != 200 {
		t.Fatalf("admin create folder: %d", st)
	}
	outsiderID := e.users["outsider"].ID
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares",
		map[string]any{"subject_type": "user", "subject_id": outsiderID}, nil); st != 403 {
		t.Fatalf("share while disabled: %d", st)
	}
	// settings: member cannot toggle (workspaces:update), admin can
	if st := member.do("PUT", "/api/v1/workspaces/ws-a/sharing-settings", map[string]any{"sharing_enabled": true}, nil); st != 403 {
		t.Fatalf("member toggles sharing: %d", st)
	}
	var settings struct {
		SharingEnabled bool `json:"sharing_enabled"`
	}
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/sharing-settings", nil, &settings); st != 200 || settings.SharingEnabled {
		t.Fatalf("sharing default: %d %+v (must be OFF by default)", st, settings)
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/sharing-settings", map[string]any{"sharing_enabled": true}, nil); st != 200 {
		t.Fatalf("admin enables sharing: %d", st)
	}
	// member lacks apps:update -> route denies before owner check
	if st := member.do("POST", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares",
		map[string]any{"subject_type": "user", "subject_id": outsiderID}, nil); st != 403 {
		t.Fatalf("member shares: %d", st)
	}
	// builder (apps:update) but NOT folder owner/admin -> 403 (grantor authority)
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares",
		map[string]any{"subject_type": "user", "subject_id": outsiderID}, nil); st != 403 {
		t.Fatalf("builder shares admin's folder: %d", st)
	}
	// builder owns this folder -> may share it
	var bf struct{ ID string }
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders", map[string]any{"name": "Own"}, &bf); st != 200 {
		t.Fatalf("builder folder: %d", st)
	}
	var sh struct {
		ID    string  `json:"id"`
		Level *string `json:"level"`
	}
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders/"+bf.ID+"/shares",
		map[string]any{"subject_type": "user", "subject_id": outsiderID}, &sh); st != 200 || sh.Level == nil || *sh.Level != "operate" {
		t.Fatalf("owner shares own folder: %d %+v", st, sh)
	}
	// unknown subject_type -> 400
	if st := builder.do("POST", "/api/v1/workspaces/ws-a/folders/"+bf.ID+"/shares",
		map[string]any{"subject_type": "team", "subject_id": outsiderID}, nil); st != 400 {
		t.Fatalf("bad subject_type: %d", st)
	}
	// workspace-subject share writes audit rows in BOTH workspaces
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares",
		map[string]any{"subject_type": "workspace", "subject_id": e.wsB.ID}, nil); st != 200 {
		t.Fatalf("admin workspace share: %d", st)
	}
	var nA, nB int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from meadow.audit_events where workspace_id = $1 and action = 'folder.share'`, e.wsA.ID).Scan(&nA))
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from meadow.audit_events where workspace_id = $1 and action = 'folder.share.inbound'`, e.wsB.ID).Scan(&nB))
	if nA == 0 || nB == 0 {
		t.Fatalf("audit rows: home=%d subject=%d (both required)", nA, nB)
	}
	// list + revoke
	var list []map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares", nil, &list); st != 200 || len(list) != 1 {
		t.Fatalf("list shares: %d %v", st, list)
	}
	sid := list[0]["id"].(string)
	if st := builder.do("DELETE", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares/"+sid, nil, nil); st != 403 {
		t.Fatalf("builder revokes admin's folder share: %d", st)
	}
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/folders/"+f.ID+"/shares/"+sid, nil, nil); st != 200 {
		t.Fatalf("admin revokes: %d", st)
	}
	var unA int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from meadow.audit_events where workspace_id = $1 and action = 'folder.unshare'`, e.wsA.ID).Scan(&unA))
	if unA == 0 {
		t.Fatal("no unshare audit row")
	}
	// app-level shares
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "public"}, nil); st != 200 {
		t.Fatalf("public app share: %d", st)
	}
	var pubList []map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares", nil, &pubList); st != 200 || len(pubList) != 1 {
		t.Fatalf("list app shares: %d %v", st, pubList)
	}
	if pubList[0]["level"] != nil {
		t.Fatalf("public share must have null level: %v", pubList[0])
	}
}

func TestMeSharedProjection(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	outsider := e.login("outsider")
	must(t, e.svc.SetSharingEnabled(ctx, e.wsA.ID, true))
	appID := ""
	must(t, e.svc.DB.QueryRow(ctx, `select id from meadow.apps where slug = 'fixture-crm' and workspace_id = $1`, e.wsA.ID).Scan(&appID))
	// before any share: outsider sees 404 on the workspace (catalog hidden, A5)
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("outsider catalog: %d (must be 404)", st)
	}
	var shared []map[string]any
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("me/shared pre-grant: %d %v", st, shared)
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares",
		map[string]any{"subject_type": "user", "subject_id": e.users["outsider"].ID}, nil); st != 200 {
		t.Fatalf("grant: %d", st)
	}
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 1 {
		t.Fatalf("me/shared: %d %v", st, shared)
	}
	row := shared[0]
	if row["slug"] != "fixture-crm" || row["workspace"] != "ws-a" || row["level"] != "operate" {
		t.Fatalf("projection: %v", row)
	}
	if row["via_name"] == nil || row["via_name"] == "" {
		t.Fatalf("via_name missing: %v", row)
	}
	// A5: the projection must not leak home-workspace internals
	for k := range row {
		switch k {
		case "app_id", "slug", "name", "kind", "color", "version", "folder_id", "folder_path", "level", "via_name", "workspace", "url":
		default:
			t.Fatalf("unexpected projection field %q (A5 leak)", k)
		}
	}
	// catalog and other apps still 404 for the recipient
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/apps", nil, nil); st != 404 {
		t.Fatalf("outsider catalog after share: %d", st)
	}
	if st := outsider.do("GET", "/api/v1/workspaces/ws-a/users", nil, nil); st != 404 {
		t.Fatalf("outsider member list: %d", st)
	}
	// revoke -> gone on the very next request
	var shares []map[string]any
	must(t, e.svc.DB.QueryRow(ctx, `select 1`).Scan(new(int)))
	rows, err := e.svc.DB.Query(ctx, `select id from meadow.shares`)
	must(t, err)
	for rows.Next() {
		var id string
		must(t, rows.Scan(&id))
		shares = append(shares, map[string]any{"id": id})
	}
	rows.Close()
	if len(shares) != 1 {
		t.Fatalf("shares: %v", shares)
	}
	if st := admin.do("DELETE", "/api/v1/workspaces/ws-a/apps/fixture-crm/shares/"+shares[0]["id"].(string), nil, nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	if st := outsider.do("GET", "/api/v1/me/shared", nil, &shared); st != 200 || len(shared) != 0 {
		t.Fatalf("me/shared post-revoke: %d %v (revocation must be immediate)", st, shared)
	}
}

func TestPinsHTTP(t *testing.T) {
	e := setup(t)
	member := e.login("member")
	appID := ""
	must(t, e.svc.DB.QueryRow(ctx, `select id from meadow.apps where slug = 'fixture-crm' and workspace_id = $1`, e.wsA.ID).Scan(&appID))
	if st := member.do("POST", "/api/v1/me/pins", map[string]any{"app_id": appID}, nil); st != 200 {
		t.Fatalf("pin: %d", st)
	}
	var pins []map[string]any
	if st := member.do("GET", "/api/v1/me/pins", nil, &pins); st != 200 || len(pins) != 1 || pins[0]["slug"] != "fixture-crm" {
		t.Fatalf("list pins: %d %v", st, pins)
	}
	if st := member.do("DELETE", "/api/v1/me/pins/"+appID, nil, nil); st != 200 {
		t.Fatalf("unpin: %d", st)
	}
	if st := member.do("POST", "/api/v1/me/pins", map[string]any{"app_id": "99999999-9999-9999-9999-999999999999"}, nil); st != 404 {
		t.Fatalf("pin missing app: %d", st)
	}
	// anonymous cannot
	if st := e.anon().do("GET", "/api/v1/me/pins", nil, nil); st == 200 {
		t.Fatal("anon pins must not be 200")
	}
}
