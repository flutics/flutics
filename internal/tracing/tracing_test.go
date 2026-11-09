package tracing

import (
	"context"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("MEADOW_OTLP_ENDPOINT", "")
	t.Setenv("MEADOW_OTLP_SERVICE_NAME", "")
	c := Load()
	if c.Enabled() {
		t.Fatal("tracing must be off without MEADOW_OTLP_ENDPOINT")
	}
	if c.ServiceName != "meadow" {
		t.Fatalf("service name = %q, want meadow", c.ServiceName)
	}
}

func TestLoadReadsEnv(t *testing.T) {
	t.Setenv("MEADOW_OTLP_ENDPOINT", "http://collector:4318")
	t.Setenv("MEADOW_OTLP_SERVICE_NAME", "meadow-staging")
	t.Setenv("MEADOW_OTLP_INSECURE", "true")
	c := Load()
	if !c.Enabled() {
		t.Fatal("endpoint set but tracing reported disabled")
	}
	if c.ServiceName != "meadow-staging" {
		t.Fatalf("service name = %q", c.ServiceName)
	}
	if !c.Insecure {
		t.Fatal("MEADOW_OTLP_INSECURE=true not honoured")
	}
}

func TestSetupDisabledIsNoop(t *testing.T) {
	shutdown, err := Setup(context.Background(), Config{}, "test")
	if err != nil {
		t.Fatalf("disabled Setup returned error: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("no-op shutdown returned error: %v", err)
	}
}

func TestTruncateSQL(t *testing.T) {
	if got := truncateSQL("select\n  1"); got != "select 1" {
		t.Fatalf("whitespace not collapsed: %q", got)
	}
	long := strings.Repeat("x", 400)
	got := truncateSQL(long)
	// 256 bytes of SQL plus the multi-byte ellipsis.
	if len(got) > 260 || !strings.HasSuffix(got, "…") {
		t.Fatalf("long statement not truncated: len=%d suffix=%q", len(got), got[len(got)-3:])
	}
}
