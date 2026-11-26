package opslog

import (
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestRedactSecretsInAttrs(t *testing.T) {
	m := AttrsToMap([]slog.Attr{
		slog.String("authorization", "Bearer supersecret"),
		slog.String("method", "GET"),
		slog.String("api_token", "tok-abc"),
		slog.String("password_reset", "hunter2"),
		slog.String("body", "should not appear"),
		slog.String("nested_ok", "visible"),
	})
	if m["authorization"] != "[redacted]" || m["api_token"] != "[redacted]" || m["password_reset"] != "[redacted]" {
		t.Fatalf("secrets not redacted: %#v", m)
	}
	if _, ok := m["body"]; ok {
		t.Fatal("body key must be dropped")
	}
	if m["method"] != "GET" || m["nested_ok"] != "visible" {
		t.Fatalf("unexpected attrs: %#v", m)
	}
}

func TestRedactNestedMapAndTruncateMessage(t *testing.T) {
	long := strings.Repeat("x", 2500)
	msg := CapMessage(long)
	if utf8.RuneCountInString(msg) > maxMessageRunes+3 {
		t.Fatalf("message not capped: runes=%d", utf8.RuneCountInString(msg))
	}
	huge := strings.Repeat("y", maxJSONBytes+100)
	m := AttrsToMap([]slog.Attr{slog.String("detail", huge)})
	if m["detail"] == huge {
		t.Fatal("large string should be truncated")
	}
}

func TestRedactAdversarialKeyNames(t *testing.T) {
	cases := []string{
		"X-Authorization-Hint", "user_password_hint", "refresh_token", "Set-Cookie",
		"client_secret_id", "MY_API_KEY", "request_body",
	}
	for _, k := range cases {
		m := AttrsToMap([]slog.Attr{slog.String(k, "leak")})
		if k == "request_body" {
			if _, ok := m[k]; ok {
				t.Fatalf("%s should be dropped", k)
			}
			continue
		}
		if m[k] != "[redacted]" {
			t.Fatalf("%s: got %#v", k, m[k])
		}
	}
}
