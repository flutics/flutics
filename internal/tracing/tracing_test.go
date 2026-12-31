package tracing

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("FLUTICS_OTLP_ENDPOINT", "")
	if Load().Enabled() {
		t.Fatal("tracing must be off without FLUTICS_OTLP_ENDPOINT")
	}
}

func TestLoadReadsEnv(t *testing.T) {
	t.Setenv("FLUTICS_OTLP_ENDPOINT", "http://collector:4318")
	c := Load()
	if !c.Enabled() {
		t.Fatal("endpoint set but tracing reported disabled")
	}
	if c.Endpoint != "http://collector:4318" {
		t.Fatalf("endpoint = %q", c.Endpoint)
	}
}

func TestSetupEnabled(t *testing.T) {
	prev := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(prev) })
	shutdown, err := Setup(context.Background(), Config{Endpoint: "http://127.0.0.1:1"}, "test")
	if err != nil {
		t.Fatalf("enabled Setup returned error: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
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

// A failed query must not export the database error text: PostgreSQL echoes
// bound values into some messages, and spans leave the process.
func TestFailedQuerySpanOmitsErrorText(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tr := &PgxTracer{Tracer: tp.Tracer("test")}
	ctx := tr.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{
		SQL: "select $1::integer", Args: []any{"SENTINEL-VALUE"},
	})
	tr.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{
		Err: errors.New(`invalid input syntax for type integer: "SENTINEL-VALUE"`),
	})

	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("got %d spans", len(spans))
	}
	sp := spans[0]
	if sp.Status().Description != "query failed" {
		t.Fatalf("status description leaked: %q", sp.Status().Description)
	}
	for _, ev := range sp.Events() {
		if strings.Contains(ev.Name, "SENTINEL") {
			t.Fatalf("event leaked the value: %q", ev.Name)
		}
	}
	for _, kv := range sp.Attributes() {
		if strings.Contains(kv.Value.Emit(), "SENTINEL") {
			t.Fatalf("attribute %q leaked the value: %q", kv.Key, kv.Value.Emit())
		}
	}
}
