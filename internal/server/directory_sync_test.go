package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestSCIMPatchOperationsCasing(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	var tk struct{ Token string }
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &tk); st != 201 {
		t.Fatalf("token: %d", st)
	}
	var u map[string]any
	if st := e.scim(tk.Token, "POST", "/Users", map[string]any{
		"userName": "patch@t.test", "active": true,
	}, &u); st != 201 {
		t.Fatalf("create: %d", st)
	}
	uid := u["id"].(string)
	if st := e.scim(tk.Token, "PATCH", "/Users/"+uid, map[string]any{
		"schemas":    []string{scimPatch},
		"operations": []map[string]any{{"op": "replace", "path": "active", "value": false}},
	}, &u); st != 200 || u["active"] != false {
		t.Fatalf("lowercase operations: %d %v", st, u)
	}
}

func TestSCIMGroupRenameAndExternalID(t *testing.T) {
	e := setup(t)
	admin := e.login("owner")
	var tk struct{ Token string }
	admin.do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &tk)
	var g map[string]any
	if st := e.scim(tk.Token, "POST", "/Groups", map[string]any{"displayName": "Old", "externalId": "ext-1"}, &g); st != 201 {
		t.Fatalf("create group: %d", st)
	}
	gid := g["id"].(string)
	if st := e.scim(tk.Token, "PATCH", "/Groups/"+gid, map[string]any{
		"schemas": []string{scimPatch},
		"Operations": []map[string]any{
			{"op": "Replace", "path": "displayName", "value": "Renamed"},
			{"op": "Replace", "path": "externalId", "value": "ext-2"},
		},
	}, &g); st != 200 {
		t.Fatalf("patch group: %d", st)
	}
	got, err := e.svc.GetGroup(ctx, e.wsA.ID, gid)
	must(t, err)
	if got.Name != "Renamed" || got.ExternalID == nil || *got.ExternalID != "ext-2" {
		t.Fatalf("group after patch: %+v", got)
	}
}

func TestGoogleDirectorySyncHTTP(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	sa, _ := json.Marshal(map[string]string{
		"client_email": "svc@test.local", "private_key": string(pemBytes), "token_uri": "http://evil.example/oauth/token",
	})

	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "fake", "token_type": "Bearer"})
	}))
	t.Cleanup(oauthSrv.Close)
	oldTok := core.GoogleOAuthTokenURL
	core.GoogleOAuthTokenURL = oauthSrv.URL + "/token"
	t.Cleanup(func() { core.GoogleOAuthTokenURL = oldTok })

	dir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "auth", 401)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/users"):
			if r.URL.Query().Get("pageToken") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"users": []map[string]any{
						{"id": "g1", "primaryEmail": "guser@corp.test", "name": map[string]string{"fullName": "G User"}, "suspended": false},
					},
					"nextPageToken": "p2",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"users": []map[string]any{}})
		case strings.Contains(r.URL.Path, "/groups") && !strings.Contains(r.URL.Path, "/members"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"groups": []map[string]any{{"id": "grp1", "name": "Engineering"}},
			})
		case strings.Contains(r.URL.Path, "/members"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"members": []map[string]any{{"id": "g1", "email": "guser@corp.test", "type": "USER"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dir.Close)
	old := core.GoogleDirectoryAPI
	core.GoogleDirectoryAPI = dir.URL
	t.Cleanup(func() { core.GoogleDirectoryAPI = old })

	cfg := map[string]any{
		"customer": "my_customer", "admin_email": "admin@corp.test", "credentials": string(sa),
		"enabled": true, "sync_every_seconds": 1800,
	}
	if st := admin.do("PUT", "/api/v1/workspaces/ws-a/directory-sync", cfg, nil); st != 200 {
		t.Fatalf("put: %d", st)
	}
	var view map[string]any
	if st := admin.do("GET", "/api/v1/workspaces/ws-a/directory-sync", nil, &view); st != 200 {
		t.Fatalf("get: %d", st)
	}
	if view["credentials"] != nil {
		t.Fatal("credentials must not be returned")
	}
	if view["has_credentials"] != true {
		t.Fatalf("view: %v", view)
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/directory-sync/run", nil, &view); st != 200 {
		t.Fatalf("run: %d", st)
	}
	u, err := e.svc.FindUserByEmail(ctx, "guser@corp.test")
	must(t, err)
	if !e.svc.IsMember(ctx, e.wsA.ID, u.ID) {
		t.Fatal("user should be workspace member")
	}
	if st := admin.do("POST", "/api/v1/workspaces/ws-a/directory-sync/run", nil, nil); st != 200 {
		t.Fatalf("second run: %d", st)
	}
	if st := e.login("member").do("PUT", "/api/v1/workspaces/ws-a/directory-sync", cfg, nil); st != 403 {
		t.Fatalf("member put: %d", st)
	}
}

func TestSCIMMarkSyncedPreservesGoogleSource(t *testing.T) {
	e := setup(t)
	ext := "google-ext"
	g, err := e.svc.CreateGroup(ctx, e.wsA.ID, "FromGoogle", "", "google", &ext)
	must(t, err)
	var tk struct{ Token string }
	e.login("owner").do("POST", "/api/v1/workspaces/ws-a/scim-tokens", nil, &tk)
	var body map[string]any
	if st := e.scim(tk.Token, "PUT", "/Groups/"+g.ID, map[string]any{
		"displayName": "FromGoogle", "members": []map[string]any{},
	}, &body); st != 200 {
		t.Fatalf("scim put: %d", st)
	}
	got, err := e.svc.GetGroup(ctx, e.wsA.ID, g.ID)
	must(t, err)
	if got.Source != "google" {
		t.Fatalf("source=%q", got.Source)
	}
}
