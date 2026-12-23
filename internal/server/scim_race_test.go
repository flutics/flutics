package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

// scimSuspendStatus sends one SCIM PATCH without touching testing from the
// request goroutine.
func scimSuspendStatus(e *env, hc *http.Client, tok, userID string) (int, error) {
	body, _ := json.Marshal(map[string]any{"Operations": []map[string]any{{
		"op": "replace", "path": "active", "value": false,
	}}})
	r, err := http.NewRequest("PATCH", e.srv.URL+"/scim/v2/Users/"+userID, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Content-Type", "application/scim+json")
	resp, err := hc.Do(r)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

func instanceSCIMToken(t *testing.T, e *env) string {
	t.Helper()
	var tk struct{ Token string }
	if st := e.login("owner").do("POST", "/api/v1/admin/identity/scim-tokens", nil, &tk); st != 201 || tk.Token == "" {
		t.Fatalf("instance scim token: %d %+v", st, tk)
	}
	return tk.Token
}

// Concurrent deactivations used to each read the guard before any status change,
// so four of them could suspend every active instance admin. Exactly one of N
// must now be refused, because the deactivations serialize on the admin rows.
func TestSCIMConcurrentDeactivationKeepsAnActiveInstanceAdmin(t *testing.T) {
	e := setup(t)
	tok := instanceSCIMToken(t, e)
	ownerID := e.users["owner"].ID
	admins := []string{ownerID, e.users["admin"].ID, e.users["builder"].ID, e.users["member"].ID}
	for _, id := range admins[1:] {
		must(t, e.svc.GrantInstanceAdmin(ctx, id, ownerID))
	}

	hc := &http.Client{Timeout: 30 * time.Second}
	start := make(chan struct{})
	statuses := make(chan int, len(admins))
	var wg sync.WaitGroup
	for _, id := range admins {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			st, err := scimSuspendStatus(e, hc, tok, id)
			if err != nil {
				statuses <- 0
				return
			}
			statuses <- st
		}()
	}
	close(start)
	wg.Wait()
	close(statuses)

	got := map[int]int{}
	for st := range statuses {
		got[st]++
	}
	if got[200] != len(admins)-1 || got[409] != 1 {
		t.Fatalf("concurrent deactivations of %d admins: statuses %v, want %d ok and one refused", len(admins), got, len(admins)-1)
	}
	var activeAdmins int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where is_instance_admin and status = 'active'`).Scan(&activeAdmins); err != nil {
		t.Fatal(err)
	}
	if activeAdmins != 1 {
		t.Fatalf("active instance admins after concurrent deactivation = %d, want 1", activeAdmins)
	}
}

// Only a deactivation of an instance admin may wait on the admin rows; an
// ordinary suspension must not queue behind one.
func TestSCIMNonAdminSuspensionDoesNotWaitOnInstanceAdmins(t *testing.T) {
	e := setup(t)
	tok := instanceSCIMToken(t, e)

	locker, err := e.svc.DB.Acquire(ctx)
	must(t, err)
	defer locker.Release()
	tx, err := locker.Begin(ctx)
	must(t, err)
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `select 1 from flutics.users where is_instance_admin for update`); err != nil {
		t.Fatal(err)
	}

	st, err := scimSuspendStatus(e, &http.Client{Timeout: 5 * time.Second}, tok, e.users["viewer"].ID)
	if err != nil {
		t.Fatalf("non-admin suspension waited on the admin rows: %v", err)
	}
	if st != 200 {
		t.Fatalf("non-admin suspension: want 200, got %d", st)
	}
}

func TestSCIMMutationsCannotDeactivateLastInstanceAdmin(t *testing.T) {
	e := setup(t)
	ownerID := e.users["owner"].ID
	tok := instanceSCIMToken(t, e)
	cases := []struct {
		method string
		path   string
		body   any
	}{
		{"PUT", "/Users/" + ownerID, map[string]any{"active": false}},
		{"PATCH", "/Users/" + ownerID, map[string]any{"Operations": []map[string]any{{"op": "replace", "value": map[string]any{"active": false}}}}},
		{"PATCH", "/Users/" + ownerID, map[string]any{"Operations": []map[string]any{{"op": "replace", "path": "active", "value": false}}}},
	}
	for _, tc := range cases {
		if st := e.scim(tok, tc.method, tc.path, tc.body, nil); st != 409 {
			t.Fatalf("%s %s last admin: want 409, got %d", tc.method, tc.path, st)
		}
	}
	if st := e.scim(tok, "DELETE", "/Users/"+ownerID, nil, nil); st != 409 {
		t.Fatalf("DELETE last admin: want 409, got %d", st)
	}
	if !e.svc.IsMember(ctx, e.wsA.ID, ownerID) {
		t.Fatal("refused instance deprovision removed a membership")
	}
	u, err := e.svc.GetUser(ctx, ownerID)
	must(t, err)
	if u.Status != "active" || !e.svc.IsInstanceAdmin(ctx, ownerID) {
		t.Fatalf("owner after refused deactivations: status=%s admin=%v", u.Status, e.svc.IsInstanceAdmin(ctx, ownerID))
	}

	var created map[string]any
	if st := e.scim(tok, "POST", "/Users", map[string]any{
		"userName": "inactive@t.test", "active": false,
	}, &created); st != 201 {
		t.Fatalf("create inactive user: %d %v", st, created)
	}
	u, err = e.svc.FindUserByEmail(ctx, "inactive@t.test")
	must(t, err)
	if u.Status != "suspended" {
		t.Fatalf("created inactive user status = %s", u.Status)
	}
}

func TestSCIMMutationsThatRefuseLeaveNoMembership(t *testing.T) {
	e := setup(t)
	ownerID := e.users["owner"].ID
	outsider := e.login("outsider")
	owner := e.login("owner")
	var wsBTok, wsATok struct{ Token string }
	if st := outsider.do("POST", "/api/v1/workspaces/ws-b/scim-tokens", nil, &wsBTok); st != 201 || wsBTok.Token == "" {
		t.Fatalf("ws-b scim token: %d %+v", st, wsBTok)
	}
	if st := owner.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &wsATok); st != 201 || wsATok.Token == "" {
		t.Fatalf("ws-a scim token: %d %+v", st, wsATok)
	}
	if st := e.scim(wsBTok.Token, "POST", "/Users", map[string]any{
		"userName": "owner@t.test", "active": false,
	}, nil); st != 409 {
		t.Fatalf("workspace create of the last admin: want 409, got %d", st)
	}
	if e.svc.IsMember(ctx, e.wsB.ID, ownerID) {
		t.Fatal("refused workspace create added the last admin")
	}
	must(t, e.svc.AddMember(ctx, e.wsB.ID, ownerID, "local"))
	must(t, e.svc.SetSubjectRoles(ctx, e.wsA.ID, "user", e.users["admin"].ID, []string{e.svc.BuiltinRoleID(ctx, "Owner")}))
	if st := e.scim(wsATok.Token, "DELETE", "/Users/"+ownerID, nil, nil); st != 204 {
		t.Fatalf("workspace delete with another membership: want 204, got %d", st)
	}
	u, err := e.svc.GetUser(ctx, ownerID)
	must(t, err)
	if e.svc.IsMember(ctx, e.wsA.ID, ownerID) || !e.svc.IsMember(ctx, e.wsB.ID, ownerID) || u.Status != "active" {
		t.Fatalf("workspace deprovision with another membership: wsA=%v wsB=%v status=%s", e.svc.IsMember(ctx, e.wsA.ID, ownerID), e.svc.IsMember(ctx, e.wsB.ID, ownerID), u.Status)
	}
}

func TestSCIMWorkspaceDeleteCannotDeactivateLastInstanceAdmin(t *testing.T) {
	e := setup(t)
	ownerID := e.users["owner"].ID
	var token struct{ Token string }
	if st := e.login("owner").do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &token); st != 201 || token.Token == "" {
		t.Fatalf("workspace scim token: %d %+v", st, token)
	}
	if st := e.scim(token.Token, "DELETE", "/Users/"+ownerID, nil, nil); st != 409 {
		t.Fatalf("workspace delete of sole-membership last admin: want 409, got %d", st)
	}
	if !e.svc.IsMember(ctx, e.wsA.ID, ownerID) {
		t.Fatal("refused workspace delete removed the membership")
	}
	u, err := e.svc.GetUser(ctx, ownerID)
	must(t, err)
	if u.Status != "active" {
		t.Fatalf("owner status after refused delete = %s, want active", u.Status)
	}
}

func TestSCIMInstanceDeleteOfNonLastAdminSucceeds(t *testing.T) {
	e := setup(t)
	ownerID, adminID := e.users["owner"].ID, e.users["admin"].ID
	must(t, e.svc.GrantInstanceAdmin(ctx, adminID, ownerID))
	token := instanceSCIMToken(t, e)
	if st := e.scim(token, "DELETE", "/Users/"+adminID, nil, nil); st != 204 {
		t.Fatalf("instance delete of non-last admin: want 204, got %d", st)
	}
	var activeAdmins int
	if err := e.svc.DB.QueryRow(ctx, `select count(*) from flutics.users where is_instance_admin and status = 'active'`).Scan(&activeAdmins); err != nil {
		t.Fatal(err)
	}
	if activeAdmins != 1 {
		t.Fatalf("active instance admins after deprovision = %d, want 1", activeAdmins)
	}
}
