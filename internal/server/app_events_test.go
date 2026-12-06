package server

import (
	"context"
	"testing"
)

func TestAppEventRoutesNeedWorkspaceUpdate(t *testing.T) {
	e := setup(t)
	base := "/api/v1/workspaces/" + e.wsA.Slug + "/app-events"
	id := "00000000-0000-0000-0000-000000000000"
	calls := []struct {
		method, path string
		body         any
		want         int // for an admin
	}{
		{"GET", base, nil, 200},
		{"GET", base + "/deliveries", nil, 200},
		{"GET", base + "/deliveries?status=nope", nil, 400},
		{"PATCH", base + "/subscriptions/" + id, map[string]any{"enabled": false}, 404},
		{"PATCH", base + "/subscriptions/" + id, map[string]any{}, 400},
		{"POST", base + "/deliveries/" + id + "/retry", nil, 404},
		{"POST", base + "/events/not-a-uuid/replay", nil, 404},
	}
	owner := e.login("owner")
	for _, name := range []string{"builder", "member", "viewer", "outsider"} {
		c := e.login(name)
		for _, call := range calls {
			// Members are refused before any lookup; an outsider may also get 404.
			if st := c.do(call.method, call.path, call.body, nil); st != 403 && !(name == "outsider" && st == 404) {
				t.Errorf("%s %s %s: %d", name, call.method, call.path, st)
			}
		}
	}
	for _, call := range calls {
		if st := owner.do(call.method, call.path, call.body, nil); st != call.want {
			t.Errorf("owner %s %s: %d, want %d", call.method, call.path, st, call.want)
		}
	}
}

func TestAppEventStateNeedsWorkspaceUpdate(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var appID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.apps where slug = 'fixture-crm'`).Scan(&appID))
	call := func(userID string) (int, map[string]any) {
		tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(userID, appID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
		must(t, err)
		c := e.anon()
		c.bearer, c.origin = tok, ""
		var out map[string]any
		return c.do("GET", scopedAppAPI("ws-a", "fixture-crm", "/app-events"), nil, &out), out
	}
	for _, name := range []string{"builder", "member", "viewer"} {
		if st, _ := call(e.users[name].ID); st != 403 {
			t.Errorf("%s: %d, want 403", name, st)
		}
	}
	st, out := call(e.users["owner"].ID)
	if _, ok := out["subscriptions"]; st != 200 || !ok {
		t.Fatalf("owner: %d %v", st, out)
	}
}
