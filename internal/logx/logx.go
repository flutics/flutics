// Package logx configures slog and attaches request-scoped fields from context.
package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"

	"github.com/flutics/flutics/internal/core"
)

var requestIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// RequestID returns a sanitized incoming X-Request-Id or a new id when absent or invalid.
func RequestID(incoming string, newID func() string) string {
	if id := SanitizeRequestID(strings.TrimSpace(incoming)); id != "" {
		return id
	}
	return newID()
}

// SanitizeRequestID returns id when it is safe to echo; otherwise "".
func SanitizeRequestID(id string) string {
	if id == "" || len(id) > 128 || !requestIDRe.MatchString(id) {
		return ""
	}
	return id
}

// New builds the process logger (json or text) at the given level.
func New(level slog.Level, format string) *slog.Logger {
	var h slog.Handler
	opts := &slog.HandlerOptions{Level: level}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		h = slog.NewJSONHandler(os.Stderr, opts)
	default:
		h = slog.NewTextHandler(os.Stderr, opts)
	}
	return slog.New(&ctxHandler{inner: h})
}

// NewWriter is like New but writes to w (tests).
func NewWriter(w io.Writer, level slog.Level, format string) *slog.Logger {
	var h slog.Handler
	opts := &slog.HandlerOptions{Level: level}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "json":
		h = slog.NewJSONHandler(w, opts)
	default:
		h = slog.NewTextHandler(w, opts)
	}
	return slog.New(&ctxHandler{inner: h})
}

type ctxHandler struct {
	inner slog.Handler
}

func (h *ctxHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	rm := core.RequestMetaFrom(ctx)
	if rm.CorrelationID != "" {
		r.AddAttrs(slog.String("request_id", rm.CorrelationID))
	}
	if rm.UserID != "" {
		r.AddAttrs(slog.String("user_id", rm.UserID))
	}
	if rm.AppSlug != "" {
		r.AddAttrs(slog.String("app_slug", rm.AppSlug))
	}
	return h.inner.Handle(ctx, r)
}

func (h *ctxHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &ctxHandler{inner: h.inner.WithAttrs(attrs)}
}

func (h *ctxHandler) WithGroup(name string) slog.Handler {
	return &ctxHandler{inner: h.inner.WithGroup(name)}
}

// WrapInner replaces the handler wrapped inside the context logger (tee, sampling, etc.).
func (h *ctxHandler) WrapInner(wrap func(slog.Handler) slog.Handler) slog.Handler {
	return &ctxHandler{inner: wrap(h.inner)}
}

// RedactHeader returns a safe value for logs (never returns secrets).
func RedactHeader(name, value string) string {
	switch strings.ToLower(name) {
	case "authorization", "cookie", "set-cookie", "x-csrf-token":
		return "[redacted]"
	default:
		if strings.Contains(strings.ToLower(name), "token") || strings.Contains(strings.ToLower(name), "password") {
			return "[redacted]"
		}
		return value
	}
}
