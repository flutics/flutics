package cell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/org"
)

func TestCellOrgGroupsRolesEffectiveGrantsHTTP(t *testing.T) {
	srv, tok, svc, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000041")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	body, _ := json.Marshal(PutOrgBody{ID: acmeID.String(), Name: "Acme"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	get := func(path, token string) *httptest.ResponseRecorder {
		return do(authReq("GET", srv.URL+"/_cell/v1/orgs/"+path, token, nil))
	}
	for _, p := range []string{"acme/groups", "acme/roles", "acme/effective-grants"} {
		if c := get(p, "").Code; c != 401 {
			t.Fatalf("%s unauth: %d", p, c)
		}
	}
	for _, p := range []string{"missing/groups", "missing/roles", "missing/effective-grants"} {
		if c := get(p, tok).Code; c != 404 {
			t.Fatalf("%s: %d", p, c)
		}
	}

	ctx := org.WithContext(org.WithSystem(t.Context()), acmeID)
	u, err := svc.CreateUser(ctx, acmeID.String(), "cell-read@t.test", "reader", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	g, err := svc.CreateOrgGroup(ctx, "Analysts", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetOrgGroupMembers(ctx, g.ID, []string{u.ID}); err != nil {
		t.Fatal(err)
	}
	var wsID string
	if err := svc.DB.QueryRow(ctx, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`, acmeID.String()).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	member := svc.BuiltinRoleID(ctx, "Member")
	if _, err := svc.DB.Exec(ctx, `insert into flutics.access_grants (org_id, scope_type, scope_id, subject_type, subject_id, role_id)
		values ($1, 'workspace', $2, 'org_group', $3, $4)`, acmeID.String(), wsID, g.ID, member); err != nil {
		t.Fatal(err)
	}

	var groups struct {
		Groups []struct {
			Name    string `json:"name"`
			Members []struct {
				ID string `json:"id"`
			} `json:"members"`
		} `json:"groups"`
	}
	rr := get("acme/groups", tok)
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &groups) != nil {
		t.Fatalf("groups: %d %s", rr.Code, rr.Body.String())
	}
	if len(groups.Groups) != 1 || groups.Groups[0].Name != "Analysts" || len(groups.Groups[0].Members) != 1 || groups.Groups[0].Members[0].ID != u.ID {
		t.Fatalf("groups: %s", rr.Body.String())
	}

	var roles struct {
		Roles []struct {
			Name        string   `json:"name"`
			Permissions []string `json:"permissions"`
		} `json:"roles"`
	}
	rr = get("acme/roles", tok)
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &roles) != nil || len(roles.Roles) == 0 {
		t.Fatalf("roles: %d %s", rr.Code, rr.Body.String())
	}

	var eff struct {
		Grants []struct {
			UserID   string `json:"user_id"`
			RoleName string `json:"role_name"`
			Via      string `json:"via"`
			ViaID    string `json:"via_id"`
		} `json:"grants"`
	}
	rr = get("acme/effective-grants", tok)
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &eff) != nil {
		t.Fatalf("effective: %d %s", rr.Code, rr.Body.String())
	}
	found := false
	for _, e := range eff.Grants {
		if e.UserID == u.ID && e.RoleName == "Member" && e.Via == "org_group" && e.ViaID == g.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected group-derived grant: %s", rr.Body.String())
	}
}
