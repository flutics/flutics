package cell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/flutics/flutics/internal/org"
)

func TestCellOrgQuotasHTTP(t *testing.T) {
	srv, tok, _, _ := cellHarness(t, true)
	acmeID, _ := org.ParseID("00000000-0000-0000-0000-000000000030")
	do := func(r *http.Request) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		srv.Config.Handler.ServeHTTP(rr, r)
		return rr
	}
	body, _ := json.Marshal(PutOrgBody{ID: acmeID.String(), Name: "Acme"})
	if c := do(authReq("PUT", srv.URL+"/_cell/v1/orgs/acme", tok, body)).Code; c != 200 {
		t.Fatal(c)
	}
	if c := do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme/quotas", "", nil)).Code; c != 401 {
		t.Fatalf("unauth: %d", c)
	}
	rr := do(authReq("GET", srv.URL+"/_cell/v1/orgs/acme/quotas", tok, nil))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	var st struct {
		Limits struct {
			Workspaces int64 `json:"workspaces"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Limits.Workspaces != 10 {
		t.Fatalf("default workspaces: %d", st.Limits.Workspaces)
	}
	patch, _ := json.Marshal(map[string]any{"workspaces": 3})
	rr = do(authReq("PATCH", srv.URL+"/_cell/v1/orgs/acme/quotas", tok, patch))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Limits.Workspaces != 3 {
		t.Fatalf("patched workspaces: %d", st.Limits.Workspaces)
	}
	rr = do(authReq("GET", srv.URL+"/_cell/v1/orgs/missing/quotas", tok, nil))
	if rr.Code != 404 {
		t.Fatalf("missing org: %d", rr.Code)
	}
}
