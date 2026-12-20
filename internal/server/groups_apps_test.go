package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func manifestWithSalesGroup(slug string) []byte {
	return []byte(fmt.Sprintf(`manifest: 1
name: Sales App
slug: %s
version: 1.0.0
toolchain: "2026.10"
groups:
  - name: Sales Team
    description: Declared in manifest
tables:
  items:
    columns:
      name: { type: text }
`, slug))
}

func TestListGroupsShowsDeclaringApps(t *testing.T) {
	e := setup(t)
	if _, err := e.svc.CreateGroup(ctx, e.wsA.ID, "Sales Team", "", "local", nil); err != nil {
		t.Fatal(err)
	}
	perms, err := rbac.Effective(ctx, e.svc.DB, e.users["admin"].ID, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Publish(ctx, core.PublishInput{
		WorkspaceID: e.wsA.ID, ManifestYAML: manifestWithSalesGroup("sales-decl"),
		Bundle:  []byte("export default function App(){return null}"),
		ActorID: e.users["admin"].ID, Perms: perms, Trigger: "test",
	}); err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin")
	var full []core.Group
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/groups", nil, &full); st != 200 {
		t.Fatalf("admin groups: %d", st)
	}
	var sales *core.Group
	for i := range full {
		if full[i].Name == "Sales Team" {
			sales = &full[i]
			break
		}
	}
	if sales == nil {
		t.Fatal("Sales Team group missing")
	}
	if len(sales.Apps) != 1 || sales.Apps[0] != "Sales App" {
		t.Fatalf("apps %+v", sales.Apps)
	}
	member := e.login("member")
	var minimal []map[string]any
	if st := member.do("GET", "/api/v1/workspaces/ws-a/groups", nil, &minimal); st != 200 {
		t.Fatalf("member groups: %d", st)
	}
	for _, row := range minimal {
		if row["apps"] != nil {
			t.Fatalf("member sees apps: %+v", row)
		}
	}
}

func TestAddUserWithGroups(t *testing.T) {
	e := setup(t)
	g, err := e.svc.CreateGroup(ctx, e.wsA.ID, "Onboarding", "", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	admin := e.login("admin")
	email := "new-invite@t.test"
	body := map[string]any{"email": email, "name": "New Invite", "groups": []string{g.ID}}
	var out map[string]any
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/users", body, &out); st != 201 {
		t.Fatalf("add user: %d %+v", st, out)
	}
	if !groupIDInUser(out, g.ID) {
		t.Fatalf("response groups %+v", out["groups"])
	}
	gs, err := e.svc.ListGroups(ctx, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	var onboarding *core.Group
	for _, x := range gs {
		if x.ID == g.ID {
			onboarding = x
			break
		}
	}
	if onboarding == nil || len(onboarding.Members) != 1 {
		t.Fatalf("members %+v", onboarding)
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/users", body, &out); st != 200 {
		t.Fatalf("re-add user: %d %+v", st, out)
	}
	gs, err = e.svc.ListGroups(ctx, e.wsA.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range gs {
		if x.ID == g.ID && len(x.Members) != 1 {
			t.Fatalf("duplicate membership: %+v", x.Members)
		}
	}
	member := e.login("member")
	if st := member.do("POST", "/api/v1/workspaces/ws-a/users", body, nil); st != 403 {
		t.Fatalf("member add user: want 403, got %d", st)
	}
}

func groupIDInUser(out map[string]any, gid string) bool {
	rows, _ := out["groups"].([]any)
	for _, r := range rows {
		switch x := r.(type) {
		case map[string]any:
			if id, _ := x["id"].(string); id == gid {
				return true
			}
		default:
			b, _ := json.Marshal(r)
			if strings.Contains(string(b), gid) {
				return true
			}
		}
	}
	return false
}
