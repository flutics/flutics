package cell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/org"
)

func TestCellOrgAccessGrantsHTTP(t *testing.T) {
	srv, tok, svc, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000040")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	body, _ := json.Marshal(PutOrgBody{ID: acmeID.String(), Name: "Acme"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	if c := do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme/access-grants", "", nil)).Code; c != 401 {
		t.Fatalf("unauth: %d", c)
	}
	rr := do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme/access-grants", tok, nil))
	if rr.Code != 200 {
		t.Fatalf("grants: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Grants []struct {
			ScopeType string `json:"scope_type"`
		} `json:"grants"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Grants == nil {
		t.Fatal("grants array should not be null")
	}
	sys := org.WithSystem(t.Context())
	ctx := org.WithContext(sys, acmeID)
	var wsID string
	if err := svc.DB.QueryRow(ctx, `select id::text from flutics.workspaces where org_id = $1 and slug = 'default'`, acmeID.String()).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	u, err := svc.CreateUser(ctx, acmeID.String(), "cell-grant@t.test", "grant", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	member := svc.BuiltinRoleID(ctx, "Member")
	if err := svc.AddMember(ctx, wsID, u.ID, "local"); err != nil {
		t.Fatal(err)
	}
	prev := svc.Cfg.GrantsV2
	svc.Cfg.GrantsV2 = config.GrantsV2DualWrite
	t.Cleanup(func() { svc.Cfg.GrantsV2 = prev })
	if err := svc.BindRole(ctx, wsID, member, "user", u.ID); err != nil {
		t.Fatal(err)
	}
	rr = do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme/access-grants", tok, nil))
	if rr.Code != 200 {
		t.Fatalf("grants after bind: %d", rr.Code)
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Grants) < 1 {
		t.Fatalf("expected grants, got %v", out.Grants)
	}
	rr = do(authReq("GET", srv.URL+"/_cell/v1/orgs/missing/access-grants", tok, nil))
	if rr.Code != 404 {
		t.Fatalf("missing org: %d", rr.Code)
	}
}
