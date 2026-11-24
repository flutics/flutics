package tracing

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// PgxTracer records one span per query. Statement text is truncated and never
// includes arguments, which can hold secrets.
type PgxTracer struct {
	Tracer trace.Tracer
}

var _ pgx.QueryTracer = (*PgxTracer)(nil)

// NewPgxTracer returns a tracer bound to the flutics/db instrumentation scope.
func NewPgxTracer() *PgxTracer {
	return &PgxTracer{Tracer: otel.Tracer("flutics/db")}
}

type querySpanKey struct{}

type querySpanAttrsKey struct{}

// WithQuerySpanAttrs tags the next query spans in ctx with the app and query
// being served, so a slow statement can be traced back to its manifest entry.
// Arguments are never passed here.
func WithQuerySpanAttrs(ctx context.Context, appID, queryID string) context.Context {
	return context.WithValue(ctx, querySpanAttrsKey{}, [2]string{appID, queryID})
}

func (t *PgxTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "postgresql"),
		attribute.String("db.statement", truncateSQL(data.SQL)),
	}
	if ids, ok := ctx.Value(querySpanAttrsKey{}).([2]string); ok {
		attrs = append(attrs,
			attribute.String("flutics.app_id", ids[0]),
			attribute.String("flutics.query_id", ids[1]),
		)
	}
	ctx, span := t.Tracer.Start(ctx, "db.query", trace.WithAttributes(attrs...))
	return context.WithValue(ctx, querySpanKey{}, span)
}

func (t *PgxTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	span, ok := ctx.Value(querySpanKey{}).(trace.Span)
	if !ok {
		return
	}
	if data.Err != nil {
		// Never export the raw error text: PostgreSQL echoes bound values into
		// some messages, and spans leave the process.
		span.SetStatus(codes.Error, "query failed")
		var pe *pgconn.PgError
		if errors.As(data.Err, &pe) {
			span.SetAttributes(attribute.String("db.error_code", pe.Code))
		} else {
			span.SetAttributes(attribute.String("db.error_type", fmt.Sprintf("%T", data.Err)))
		}
	}
	if data.CommandTag.String() != "" {
		span.SetAttributes(attribute.String("db.operation", data.CommandTag.String()))
	}
	span.End()
}

// truncateSQL keeps spans small; the statement is for orientation, not replay.
func truncateSQL(sql string) string {
	sql = strings.Join(strings.Fields(sql), " ")
	const max = 256
	if len(sql) > max {
		return sql[:max] + "…"
	}
	return sql
}
