package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/testdb"
	"golang.org/x/oauth2"
)

func TestGoogleOAuthTokenURLIgnoresSAField(t *testing.T) {
	old := GoogleOAuthTokenURL
	GoogleOAuthTokenURL = "https://oauth2.googleapis.com/token"
	t.Cleanup(func() { GoogleOAuthTokenURL = old })
	if googleOAuthTokenURL() != "https://oauth2.googleapis.com/token" {
		t.Fatal("expected fixed token URL")
	}
}

func TestGoogleSweepWouldAbort(t *testing.T) {
	if googleSweepWouldAbort(3, 2) {
		t.Fatal("3 members 2 removals should not abort (threshold 5)")
	}
	if !googleSweepWouldAbort(30, 7) {
		t.Fatal("30 members 7 removals should abort (threshold 6)")
	}
	if googleSweepWouldAbort(30, 6) {
		t.Fatal("30 members 6 removals should not abort")
	}
}

func TestGoogleListUsersRepeatedPageToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"users":         []map[string]any{},
			"nextPageToken": "same",
		})
	}))
	t.Cleanup(srv.Close)
	old := GoogleDirectoryAPI
	GoogleDirectoryAPI = srv.URL
	t.Cleanup(func() { GoogleDirectoryAPI = old })

	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err := googleListUsers(context.Background(), hc, "my_customer")
	if err == nil || !strings.Contains(err.Error(), "repeated page token") {
		t.Fatalf("err=%v", err)
	}
}

func TestGoogleSyncSkipsLocalUser(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_sync_local")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS", "ws-g", owner.ID)
	must(t, err)
	local, err := svc.CreateUser(ctx, org, "same@corp.test", "Local", "password-123", "local", nil)
	must(t, err)
	must(t, svc.AddMember(ctx, ws.ID, local.ID, "local"))

	w := ws
	users := []googleUser{{ID: "g1", PrimaryEmail: "same@corp.test", Suspended: false}}
	users[0].Name.FullName = "From Google"
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, w, users, nil, hc, false)
	must(t, err)
	u, err := svc.FindUserByEmail(ctx, "same@corp.test")
	must(t, err)
	if u.Source != "local" {
		t.Fatalf("source=%q", u.Source)
	}
	if u.Name != "Local" {
		t.Fatalf("name=%q", u.Name)
	}
}

func TestGoogleSyncAbortsOnZeroUsers(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_sync_zero")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner2@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS2", "ws-g2", owner.ID)
	must(t, err)
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, ws, nil, nil, hc, false)
	if err == nil || !strings.Contains(err.Error(), "no users") {
		t.Fatalf("err=%v", err)
	}
}

func TestGoogleSyncSmallWorkspaceSweepProceeds(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_sync_small")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner3@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS3", "ws-g3", owner.ID)
	must(t, err)
	memberRole := svc.BuiltinRoleID(ctx, "Member")
	for i, email := range []string{"ga@corp.test", "gb@corp.test", "gc@corp.test"} {
		ext := "id" + string(rune('a'+i))
		u, err := svc.CreateUser(ctx, org, email, "G", "", "google", &ext)
		must(t, err)
		must(t, svc.AddMember(ctx, ws.ID, u.ID, "google"))
		svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{memberRole})
	}
	users := []googleUser{{ID: "ida", PrimaryEmail: "ga@corp.test", Suspended: false}}
	users[0].Name.FullName = "Ga"
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, ws, users, nil, hc, false)
	if err != nil {
		t.Fatalf("small sweep should proceed: %v", err)
	}
}

func TestGoogleSyncAbortsOnMassRemoval(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_sync_mass")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner4@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS4", "ws-g4", owner.ID)
	must(t, err)
	memberRole := svc.BuiltinRoleID(ctx, "Member")
	for i := 0; i < 30; i++ {
		email := fmt.Sprintf("bulk%d@corp.test", i)
		ext := fmt.Sprintf("id-%d", i)
		u, err := svc.CreateUser(ctx, org, email, "G", "", "google", &ext)
		must(t, err)
		must(t, svc.AddMember(ctx, ws.ID, u.ID, "google"))
		svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{memberRole})
	}
	users := []googleUser{{ID: "id-0", PrimaryEmail: "bulk0@corp.test", Suspended: false}}
	users[0].Name.FullName = "Ga"
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, ws, users, nil, hc, false)
	if err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatalf("err=%v", err)
	}
}

func TestDirectorySuspendAdminCycleNoAutoReactivate(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_dir_susp")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner5@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS5", "ws-g5", owner.ID)
	must(t, err)
	ext := "gid1"
	u, err := svc.CreateUser(ctx, org, "cycle@corp.test", "Cycle", "", "google", &ext)
	must(t, err)
	must(t, svc.AddMember(ctx, ws.ID, u.ID, "google"))
	must(t, svc.suspendForDirectory(ctx, u.ID))
	must(t, svc.SetUserStatus(ctx, u.ID, "active"))
	must(t, svc.SetUserStatus(ctx, u.ID, "suspended"))
	users := []googleUser{{ID: ext, PrimaryEmail: "cycle@corp.test", Suspended: false}}
	users[0].Name.FullName = "Cycle"
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, ws, users, nil, hc, false)
	must(t, err)
	got, err := svc.GetUser(ctx, u.ID)
	must(t, err)
	if got.Status != "suspended" {
		t.Fatalf("status=%q", got.Status)
	}
}

func ptr(s string) *string { return &s }
