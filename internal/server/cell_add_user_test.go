package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCellAddUserIssuesEnrollment(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	base := e.svc.Cfg.Cell.BaseDomain
	hostA := cellHost(slugA, base)

	var cpCalls int
	cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cpCalls++
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "/admin/v1/orgs/"+slugA+"/members") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"enrollment_url":"https://login.test/enroll/abc"}`))
	}))
	t.Cleanup(cpSrv.Close)

	e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
	e.svc.Cfg.Cell.CPAdminToken = "cp-admin-test-token"

	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	// Default workspace for org A
	wsSlug := "default"
	body := map[string]string{"email": "new-hire@example.com", "name": "New Hire"}
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/"+wsSlug+"/users", csrf, body, nil)
	if st != http.StatusCreated {
		t.Fatalf("add user: %d", st)
	}
	if cpCalls != 1 {
		t.Fatalf("cp calls: %d", cpCalls)
	}

	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/v1/workspaces/"+wsSlug+"/users", nil)
	req.Host = hostA
	req.AddCookie(hc.Jar.Cookies(req.URL)[0])
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("list users: %d", resp.StatusCode)
	}
}

func TestCellAddUserRejectsPassword(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
		map[string]string{"email": "pw-user@example.com", "password": "nope"}, nil)
	if st != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", st)
	}
}

func TestCellAddUserMissingCPConfig(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	e.svc.Cfg.Cell.CPAdminOrigin = ""
	e.svc.Cfg.Cell.CPAdminToken = ""
	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	var out map[string]any
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
		map[string]string{"email": "nocp@example.com", "name": "No CP"}, &out)
	if st != http.StatusMultiStatus {
		t.Fatalf("want 207, got %d", st)
	}
	if out["added"] != true {
		t.Fatalf("added: %#v", out["added"])
	}
	warns, _ := out["warnings"].([]any)
	if len(warns) == 0 {
		t.Fatal("expected warnings")
	}
	req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/api/v1/workspaces/default/users", nil)
	req.Host = hostA
	req.AddCookie(hc.Jar.Cookies(req.URL)[0])
	resp, err := hc.Do(req)
	must(t, err)
	defer resp.Body.Close()
	var listed []map[string]any
	json.NewDecoder(resp.Body).Decode(&listed)
	for _, u := range listed {
		if u["email"] == "nocp@example.com" {
			return
		}
	}
	t.Fatal("user not in workspace after partial CP failure")
}

func TestCellAddUserCPUnauthorized(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	t.Cleanup(cpSrv.Close)
	e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
	e.svc.Cfg.Cell.CPAdminToken = "wrong-token"

	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	var out map[string]any
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
		map[string]string{"email": "bad-cp-tok@example.com", "name": "X"}, &out)
	if st != http.StatusMultiStatus {
		t.Fatalf("want 207, got %d", st)
	}
	if out["added"] != true {
		t.Fatalf("added: %#v", out["added"])
	}
}

func TestCellAddUserReturnsEnrollmentURL(t *testing.T) {
	e, slugA, _ := setupCellTwoOrgs(t)
	hostA := cellHost(slugA, e.svc.Cfg.Cell.BaseDomain)
	cpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"enrollment_url":"https://login.test/enroll/xyz"}`))
	}))
	t.Cleanup(cpSrv.Close)
	e.svc.Cfg.Cell.CPAdminOrigin = cpSrv.URL
	e.svc.Cfg.Cell.CPAdminToken = "tok"

	hc, csrf := cellLogin(t, e, hostA, e.users["a"].Email)
	var out map[string]any
	st := cellPostJSON(t, hc, e, hostA, "/api/v1/workspaces/default/users", csrf,
		map[string]string{"email": "link@example.com", "name": "Link"}, &out)
	if st != http.StatusCreated {
		t.Fatalf("status %d", st)
	}
	if out["enrollment_url"] != "https://login.test/enroll/xyz" {
		b, _ := json.Marshal(out)
		t.Fatalf("response %s", b)
	}
}
