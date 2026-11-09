// Package tracing wires OpenTelemetry traces to an OTLP/HTTP collector.
// Tracing is off unless MEADOW_OTLP_ENDPOINT is set, so self-hosted instances
// pay nothing for it.
package tracing

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Config is read from the environment by Setup.
type Config struct {
	Endpoint    string  // MEADOW_OTLP_ENDPOINT, e.g. http://collector:4318
	Insecure    bool    // MEADOW_OTLP_INSECURE: plain HTTP to the collector
	SampleRatio float64 // MEADOW_OTLP_SAMPLE_RATIO, default 1
	ServiceName string  // MEADOW_OTLP_SERVICE_NAME, default meadow
}

// Load reads the tracing configuration from the environment.
func Load() Config {
	c := Config{
		Endpoint:    strings.TrimSpace(os.Getenv("MEADOW_OTLP_ENDPOINT")),
		Insecure:    envBool("MEADOW_OTLP_INSECURE"),
		SampleRatio: 1,
		ServiceName: strings.TrimSpace(os.Getenv("MEADOW_OTLP_SERVICE_NAME")),
	}
	if r, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv("MEADOW_OTLP_SAMPLE_RATIO")), 64); err == nil && r >= 0 && r <= 1 {
		c.SampleRatio = r
	}
	if c.ServiceName == "" {
		c.ServiceName = "meadow"
	}
	return c
}

func envBool(k string) bool {
	b, _ := strconv.ParseBool(strings.TrimSpace(os.Getenv(k)))
	return b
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
	opts := []otlptracehttp.Option{otlptracehttp.WithEndpointURL(c.Endpoint)}
	if c.Insecure {
		opts = append(opts, otlptracehttp.WithInsecure())
	}
	exp, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("otlp exporter: %w", err)
	}
	res, err := resource.Merge(resource.Default(), resource.NewWithAttributes(
		semconv.SchemaURL,
		semconv.ServiceName(c.ServiceName),
		semconv.ServiceVersion(version),
	))
	if err != nil {
		return nil, fmt.Errorf("otlp resource: %w", err)
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(c.SampleRatio))),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return tp.Shutdown, nil
}
