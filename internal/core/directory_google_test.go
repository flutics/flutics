package core

import (
	"context"
	"encoding/json"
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
	_, err = svc.applyGoogleDirectory(ctx, w, users, nil, hc)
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
	_, err = svc.applyGoogleDirectory(ctx, ws, nil, nil, hc)
	if err == nil || !strings.Contains(err.Error(), "no users") {
		t.Fatalf("err=%v", err)
	}
}

func TestGoogleSyncAbortsOnMassRemoval(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "google_sync_mass")
	svc := New(pool, st, cfg)
	org, err := svc.DefaultOrgID(ctx)
	must(t, err)
	owner, err := svc.CreateUser(ctx, org, "owner3@t.test", "owner", "password-123", "local", nil)
	must(t, err)
	ws, err := svc.CreateWorkspace(ctx, org, "WS3", "ws-g3", owner.ID)
	must(t, err)
	memberRole := svc.BuiltinRoleID(ctx, "Member")
	for i := 0; i < 5; i++ {
		email := "g" + string(rune('a'+i)) + "@corp.test"
		u, err := svc.CreateUser(ctx, org, email, "G", "", "google", ptr("id"+string(rune('a'+i))))
		must(t, err)
		must(t, svc.AddMember(ctx, ws.ID, u.ID, "google"))
		svc.SetSubjectRoles(ctx, ws.ID, "user", u.ID, []string{memberRole})
	}
	// One user still in directory; four would be removed (>20%).
	users := []googleUser{{ID: "ida", PrimaryEmail: "ga@corp.test", Suspended: false}}
	users[0].Name.FullName = "Ga"
	hc := oauth2.NewClient(context.Background(), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "x"}))
	_, err = svc.applyGoogleDirectory(ctx, ws, users, nil, hc)
	if err == nil || !strings.Contains(err.Error(), "aborted") {
		t.Fatalf("err=%v", err)
	}
}

func ptr(s string) *string { return &s }
