package server

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
)

// noHashSlots makes every password operation busy.
func noHashSlots(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { auth.SetHashLimit(2, 10*time.Second) })
	auth.SetHashLimit(0, 50*time.Millisecond)
}

func postStatusRetry(t *testing.T, c *client, path string, body any) (int, int) {
	t.Helper()
	var payload io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		payload = bytes.NewReader(b)
	}
	resp := c.req("POST", path, payload, "application/json")
	defer resp.Body.Close()
	ra, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	return resp.StatusCode, ra
}

func TestLoginOverloadedKnownAndUnknownAddress(t *testing.T) {
	e := setup(t)
	anon := e.anon()
	noHashSlots(t)
	st, ra := postStatusRetry(t, anon, "/api/v1/auth/login", map[string]string{
		"email": "member@t.test", "password": "wrong-password-1",
	})
	if st != 503 || ra <= 0 {
		t.Fatalf("known address: status=%d Retry-After=%d", st, ra)
	}
	st, ra = postStatusRetry(t, anon, "/api/v1/auth/login", map[string]string{
		"email": "nobody@t.test", "password": "wrong-password-1",
	})
	if st != 503 || ra <= 0 {
		t.Fatalf("unknown address: status=%d Retry-After=%d", st, ra)
	}
	st, ra = postStatusRetry(t, anon, "/api/v1/auth/cli", map[string]string{
		"email": "member@t.test", "password": "wrong-password-1",
	})
	if st != 503 || ra <= 0 {
		t.Fatalf("cli login: status=%d Retry-After=%d", st, ra)
	}
}

func TestChangePasswordAndAddUserOverloaded(t *testing.T) {
	e := setup(t)
	admin := e.login("admin")
	noHashSlots(t)
	st, ra := postStatusRetry(t, admin, "/api/v1/me/password", map[string]string{
		"current": pw, "new": "new-correct-horse-9",
	})
	if st != 503 || ra <= 0 {
		t.Fatalf("change password: status=%d Retry-After=%d", st, ra)
	}
	st, ra = postStatusRetry(t, admin, "/api/v1/workspaces/ws-a/users", map[string]string{
		"email": "busy-add@t.test", "name": "Busy", "password": "correct-horse-9",
	})
	if st != 503 || ra <= 0 {
		t.Fatalf("add user: status=%d Retry-After=%d", st, ra)
	}
}
