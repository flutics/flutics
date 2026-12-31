// Package tracing wires OpenTelemetry traces to an OTLP/HTTP collector.
// Tracing is off unless FLUTICS_OTLP_ENDPOINT is set, so self-hosted instances
// pay nothing for it.
package tracing

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Config is read from the environment by Load.
type Config struct {
	Endpoint string // FLUTICS_OTLP_ENDPOINT, e.g. http://collector:4318
}

// Load reads the tracing configuration from the environment.
func Load() Config {
	return Config{Endpoint: strings.TrimSpace(os.Getenv("FLUTICS_OTLP_ENDPOINT"))}
}

// Enabled reports whether a collector is configured.
func (c Config) Enabled() bool { return c.Endpoint != "" }

// Setup installs the global tracer provider and W3C propagator. It returns a
// shutdown func that flushes pending spans; when tracing is disabled the
// returned func is a no-op and the global provider stays the default no-op.
func Setup(ctx context.Context, c Config, version string) (func(context.Context) error, error) {
	if !c.Enabled() {
		return func(context.Context) error { return nil }, nil
	}
	// WithEndpointURL picks TLS or plain HTTP from the URL scheme.
	opts := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(c.Endpoint)}
	exp, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("otlp exporter: %w", err)
	}
	// Schemaless: a schema version other than the SDK's own makes Merge fail.
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		semconv.ServiceName("flutics"),
		semconv.ServiceVersion(version),
	))
	if err != nil {
		return nil, fmt.Errorf("otlp resource: %w", err)
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return tp.Shutdown, nil
}
