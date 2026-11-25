package cell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
)

func TestCellDirectoryUserHTTP(t *testing.T) {
	srv, tok, _, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000030")
	betaID, _ := org.ParseID("00000000-0000-0000-0000-000000000031")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	putOrg := func(slug, id, name string) {
		body, _ := json.Marshal(PutOrgBody{ID: id, Name: name})
		if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/"+slug, tok, body)).Code; c != 200 {
			t.Fatalf("put org %s: %d", slug, c)
		}
	}
	putOrg("acme", acmeID.String(), "Acme")
	putOrg("beta", betaID.String(), "Beta")
	path := srv.URL + "/_cell/v1/orgs/acme/directory-users"
	if c := do(authReq("PUT", path, "", []byte(`{"email":"a@example.com","account_id":"`+uuid.New().String()+`","org_role":"member"}`))).Code; c != 401 {
		t.Fatalf("unauth: %d", c)
	}
	patch, _ := json.Marshal(map[string]any{"users": 1})
	rr := do(authReq("PATCH", srv.URL+"/_cell/v1/orgs/acme/quotas", tok, patch))
	if rr.Code != 200 {
		t.Fatalf("patch quotas: %d %s", rr.Code, rr.Body.String())
	}
	sub1 := uuid.New().String()
	body1, _ := json.Marshal(map[string]string{
		"email": "one@example.com", "account_id": sub1, "org_role": "member",
	})
	rr = do(authReq("PUT", path, tok, body1))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("first user: %d %s", rr.Code, rr.Body.String())
	}
	rr = do(authReq("PUT", path, tok, body1))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("idempotent: %d %s", rr.Code, rr.Body.String())
	}
	body2, _ := json.Marshal(map[string]string{
		"email": "two@example.com", "account_id": uuid.New().String(), "org_role": "member",
	})
	rr = do(authReq("PUT", path, tok, body2))
	if rr.Code != http.StatusConflict {
		t.Fatalf("over cap status: %d %s", rr.Code, rr.Body.String())
	}
	var eb ErrBody
	_ = json.Unmarshal(rr.Body.Bytes(), &eb)
	if eb.Error != ErrQuotaExceeded {
		t.Fatalf("over cap code: %q", eb.Error)
	}
	betaPath := srv.URL + "/_cell/v1/orgs/beta/directory-users"
	bodyB, _ := json.Marshal(map[string]string{
		"email": "beta@example.com", "account_id": uuid.New().String(), "org_role": "member",
	})
	rr = do(authReq("PUT", betaPath, tok, bodyB))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("other org: %d %s", rr.Code, rr.Body.String())
	}
}
