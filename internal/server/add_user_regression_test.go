package server

import (
	"net/http"
	"testing"
)

func TestAddUserPasswordAndRolePreserve(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a/users"

	if st := admin.do("POST", base, map[string]string{"email": "short-pw@t.test", "password": "short"}, nil); st != http.StatusBadRequest {
		t.Fatalf("short password: want 400, got %d", st)
	}

	email := "add-user-regression@t.test"
	pass := "valid-pass-1"
	var created map[string]any
	if st := admin.do("POST", base, map[string]string{"email": email, "name": "Regression", "password": pass}, &created); st != http.StatusCreated {
		t.Fatalf("create user: want 201, got %d", st)
	}

	var loginOut struct {
		CSRF string `json:"csrf_token"`
	}
	if st := e.anon().do("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": pass}, &loginOut); st != http.StatusOK {
		t.Fatalf("login new user: want 200, got %d", st)
	}

	ownerEmail := e.users["owner"].Email
	if st := admin.do("POST", base, map[string]string{"email": ownerEmail}, nil); st != http.StatusOK {
		t.Fatalf("re-add owner: want 200, got %d", st)
	}

	var members []struct {
		Email string `json:"email"`
		Roles []struct {
			Name string `json:"name"`
		} `json:"roles"`
	}
	if st := admin.do("GET", base, nil, &members); st != http.StatusOK {
		t.Fatalf("list users: %d", st)
	}
	var ownerRoles []string
	for _, m := range members {
		if m.Email == ownerEmail {
			for _, r := range m.Roles {
				ownerRoles = append(ownerRoles, r.Name)
			}
			break
		}
	}
	if len(ownerRoles) != 1 || ownerRoles[0] != "Owner" {
		t.Fatalf("owner roles after re-add: %#v", ownerRoles)
	}
}
