package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoginTokenApplyAndUsersInvite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FLUTICS_CONFIG_DIR", dir)
	token := "flt_pat_" + "fixture"

	var inviteBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/api/v1/me":
			if auth != "Bearer "+token {
				http.Error(w, "unauthorized", 401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"user": map[string]any{"email": "ops@test", "name": "Ops"}})
		case "/api/v1/workspaces":
			json.NewEncoder(w).Encode([]map[string]string{{"slug": "default", "name": "Default"}})
		case "/api/v1/workspaces/default/config/apply":
			if auth != "Bearer "+token {
				http.Error(w, "unauthorized", 401)
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			json.NewEncoder(w).Encode(map[string]any{"dry_run": body["dry_run"], "changes": []any{}})
		case "/api/v1/workspaces/default/roles":
			json.NewEncoder(w).Encode([]map[string]string{{"id": "role-member", "name": "Member"}})
		case "/api/v1/workspaces/default/users":
			if r.Method == http.MethodGet {
				json.NewEncoder(w).Encode([]map[string]any{})
				return
			}
			if r.Method == http.MethodPost {
				json.NewDecoder(r.Body).Decode(&inviteBody)
				json.NewEncoder(w).Encode(map[string]any{"email": inviteBody["email"], "enrollment_url": "https://login.test/enroll/x"})
				return
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if err := login([]string{"--url", srv.URL, "--token", token, "--workspace", "default"}); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "config.json")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	json.Unmarshal(b, &saved)
	if saved["token"] != token {
		t.Fatalf("token not saved: %v", saved["token"])
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatal(err)
	}
	if st := (os.FileMode(0o600) &^ os.FileMode(0o777)); st != 0 {
		if info, err := os.Stat(cfgPath); err == nil && info.Mode().Perm() != 0o600 {
			t.Fatalf("config permissions: %v", info.Mode())
		}
	}

	file := filepath.Join(dir, "flutics.config.yaml")
	os.WriteFile(file, []byte("apiVersion: flutics/v1\n"), 0o600)
	if err := applyConfig([]string{file, "--dry-run"}); err != nil {
		t.Fatal(err)
	}

	if err := usersInvite([]string{"new@test.example", "--name", "New"}); err != nil {
		t.Fatal(err)
	}
	if inviteBody["email"] != "new@test.example" {
		t.Fatalf("invite body: %v", inviteBody)
	}

	if err := usersList(nil); err != nil {
		t.Fatal(err)
	}
}
