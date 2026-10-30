package server

import "testing"

func TestAdminWorkspaceSecretsRBAC(t *testing.T) {
	e := setup(t)
	wsAdmin := e.login("admin")
	owner := e.login("owner")
	base := "/api/v1/admin/workspaces/" + e.wsA.ID + "/secrets"
	if st := wsAdmin.do("PUT", base+"/via_admin", map[string]any{"value": "x", "kind": "generic"}, nil); st != 403 {
		t.Fatalf("non-instance-admin: %d", st)
	}
	if st := owner.do("PUT", base+"/via_admin", map[string]any{"value": "x", "kind": "generic"}, nil); st != 200 {
		t.Fatalf("instance admin put: %d", st)
	}
}

func TestSecretPatchKeepsVersion(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a/secrets"
	if st := admin.do("PUT", base+"/meta_test", map[string]any{"value": "sekret", "kind": "api_key", "description": "d1"}, nil); st != 200 {
		t.Fatalf("put: %d", st)
	}
	var rows []map[string]any
	if st := admin.do("GET", base, nil, &rows); st != 200 {
		t.Fatalf("list: %d", st)
	}
	var ver float64
	for _, row := range rows {
		if row["name"] == "meta_test" {
			ver, _ = row["version"].(float64)
		}
	}
	if st := admin.do("PATCH", base+"/meta_test", map[string]any{"kind": "password", "description": "d2"}, nil); st != 200 {
		t.Fatalf("patch: %d", st)
	}
	var after []map[string]any
	admin.do("GET", base, nil, &after)
	for _, row := range after {
		if row["name"] == "meta_test" {
			if row["version"].(float64) != ver {
				t.Fatalf("version changed: %v -> %v", ver, row["version"])
			}
			if row["kind"] != "password" {
				t.Fatalf("kind: %v", row["kind"])
			}
		}
	}
}

func TestSecretBadKind(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a/secrets"
	if st := admin.do("PUT", base+"/bad", map[string]any{"value": "x", "kind": "not_a_kind"}, nil); st != 400 {
		t.Fatalf("bad kind: %d", st)
	}
}
