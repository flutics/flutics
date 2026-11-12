package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeleteAppSendsDeleteToTheAppPath(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// EscapedPath, not Path: Path is already decoded, so it cannot show
		// whether the slug was escaped on the wire.
		gotMethod, gotPath, gotAuth = r.Method, r.URL.EscapedPath(), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL, Token: "tok", HTTP: srv.Client()}
	if err := c.DeleteApp("my ws", "sales ops"); err != nil {
		t.Fatalf("DeleteApp: %v", err)
	}

	if gotMethod != "DELETE" {
		t.Errorf("method = %q, want DELETE", gotMethod)
	}
	// Slugs are escaped so a name with a slash or space cannot rewrite the path.
	if want := "/api/v1/workspaces/my%20ws/apps/sales%20ops"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("authorization = %q, want %q", gotAuth, "Bearer tok")
	}
}

// A refused delete must surface the server's message, not just the status code:
// 403 here means "you can only delete apps you created", which is the whole
// reason the UI button was missing for the reporter.
func TestDeleteAppSurfacesTheServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "you can only delete apps you created"})
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL, HTTP: srv.Client()}
	err := c.DeleteApp("dev", "rap-manager")
	if err == nil {
		t.Fatal("expected an error for 403")
	}
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusForbidden {
		t.Errorf("status = %d, want 403", apiErr.Status)
	}
	if apiErr.Msg != "you can only delete apps you created" {
		t.Errorf("message = %q, want the server's message", apiErr.Msg)
	}
}
