package server

import (
	"strings"
	"testing"
)

func TestAdminWorkspaceSecretsRBAC(t *testing.T) {
	e := setup(t)
	wsAdmin := e.login("admin")
	owner := e.login("owner")
	base := "/api/v1/admin/workspaces/" + e.wsA.ID + "/secrets"
	if st := wsAdmin.do("GET", base, nil, nil); st != 403 {
		t.Fatalf("non-instance-admin get: %d", st)
	}
	if st := wsAdmin.do("PUT", base+"/via_admin", map[string]any{"value": "x", "kind": "generic"}, nil); st != 403 {
		t.Fatalf("non-instance-admin put: %d", st)
	}
	if st := wsAdmin.do("PATCH", base+"/via_admin", map[string]any{"description": "nope"}, nil); st != 403 {
		t.Fatalf("non-instance-admin patch: %d", st)
	}
	if st := wsAdmin.do("DELETE", base+"/via_admin", nil, nil); st != 403 {
		t.Fatalf("non-instance-admin delete: %d", st)
	}
	if st := owner.do("PUT", base+"/via_admin", map[string]any{"value": "x", "kind": "generic"}, nil); st != 200 {
		t.Fatalf("instance admin put: %d", st)
	}
}

func TestAdminWorkspaceSecretsBadWorkspaceID(t *testing.T) {
	e := setup(t)
	owner := e.login("owner")
	if st := owner.do("GET", "/api/v1/admin/workspaces/not-a-uuid/secrets", nil, nil); st != 400 {
		t.Fatalf("bad uuid: %d", st)
	}
	unknown := "00000000-0000-0000-0000-000000000099"
	if st := owner.do("GET", "/api/v1/admin/workspaces/"+unknown+"/secrets", nil, nil); st != 404 {
		t.Fatalf("unknown workspace: %d", st)
	}
}

func TestSecretReplaceValueKeepsKind(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a/secrets"
	if st := admin.do("PUT", base+"/kind_stay", map[string]any{"value": "v1", "kind": "api_key", "description": "keep me"}, nil); st != 200 {
		t.Fatalf("put: %d", st)
	}
	if st := admin.do("PUT", base+"/kind_stay", map[string]any{"value": "v2"}, nil); st != 200 {
		t.Fatalf("replace value: %d", st)
	}
	var rows []map[string]any
	if st := admin.do("GET", base, nil, &rows); st != 200 {
		t.Fatalf("list: %d", st)
	}
	for _, row := range rows {
		if row["name"] == "kind_stay" {
			if row["kind"] != "api_key" {
				t.Fatalf("kind: %v", row["kind"])
			}
			if row["description"] != "keep me" {
				t.Fatalf("description: %v", row["description"])
			}
			if _, ok := row["value"]; ok {
				t.Fatal("list must not include secret value")
			}
		}
	}
	var detail string
	if err := e.svc.DB.QueryRow(ctx, `select details::text from flutics.audit_events where action like 'secret.%' and target_id = 'secret:kind_stay' order by ts desc limit 1`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail, "v2") {
		t.Fatalf("audit must not contain secret value: %s", detail)
	}
}

func TestSecretPatchEmptyMetadata400(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	base := "/api/v1/workspaces/ws-a/secrets"
	if st := admin.do("PUT", base+"/empty_patch", map[string]any{"value": "x", "kind": "generic"}, nil); st != 200 {
		t.Fatalf("put: %d", st)
	}
	if st := admin.do("PATCH", base+"/empty_patch", map[string]any{}, nil); st != 400 {
		t.Fatalf("empty patch: %d", st)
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
