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

func withSaturatedHashPool(t *testing.T) (release func()) {
	t.Helper()
	origWait := 3 * time.Second
	auth.SetHashWait(150 * time.Millisecond)
	auth.SetHashConcurrency(1)
	entered := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	auth.TestSetHashRunHook(func(run func()) {
		entered <- struct{}{}
		<-releaseCh
		run()
	})
	t.Cleanup(func() {
		auth.TestSetHashRunHook(nil)
		auth.SetHashConcurrency(2)
		auth.SetHashWait(origWait)
	})
	go func() { _, _ = auth.HashPassword(t.Context(), "blocker-abcdef") }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("hash slot did not start")
	}
	return func() { close(releaseCh) }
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
	release := withSaturatedHashPool(t)
	defer release()

	anon := e.anon()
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
	release := withSaturatedHashPool(t)
	defer release()

	admin := e.login("admin")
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