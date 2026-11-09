package tracing

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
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

// NewPgxTracer returns a tracer bound to the meadow/db instrumentation scope.
func NewPgxTracer() *PgxTracer {
	return &PgxTracer{Tracer: otel.Tracer("meadow/db")}
}

type querySpanKey struct{}

func (t *PgxTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx, span := t.Tracer.Start(ctx, "db.query", trace.WithAttributes(
		attribute.String("db.system", "postgresql"),
		attribute.String("db.statement", truncateSQL(data.SQL)),
	))
	return context.WithValue(ctx, querySpanKey{}, span)
}

func (t *PgxTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	span, ok := ctx.Value(querySpanKey{}).(trace.Span)
	if !ok {
		return
	}
	if data.Err != nil {
		span.RecordError(data.Err)
		span.SetStatus(codes.Error, data.Err.Error())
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
