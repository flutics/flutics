package logx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestRequestIDPropagatesAndRejectsInvalid(t *testing.T) {
	got := RequestID("abc-123", func() string { return "new" })
	if got != "abc-123" {
		t.Fatalf("want propagated id, got %q", got)
	}
	if RequestID("bad id!", func() string { return "new" }) != "new" {
		t.Fatal("invalid incoming id should be replaced")
	}
	if RequestID("", func() string { return "gen" }) != "gen" {
		t.Fatal("empty incoming id should be replaced")
	}
}

func TestJSONLogContainsRequestIDNotAuthorization(t *testing.T) {
	var buf bytes.Buffer
	log := NewWriter(&buf, slog.LevelInfo, "json")
	ctx := core.WithRequestMeta(context.Background(), core.RequestMeta{CorrelationID: "req-1"})
	log.InfoContext(ctx, "http.access", "method", "GET", "authorization", RedactHeader("Authorization", "Bearer sekrit"))
	line := strings.TrimSpace(buf.String())
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("json: %v\n%s", err, line)
	}
	if m["request_id"] != "req-1" {
		t.Fatalf("request_id: %v", m["request_id"])
	}
	if strings.Contains(line, "sekrit") {
		t.Fatalf("secret leaked in log: %s", line)
	}
	if m["authorization"] != "[redacted]" {
		t.Fatalf("authorization field: %v", m["authorization"])
	}
}
