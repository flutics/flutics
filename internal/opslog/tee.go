package opslog

import (
	"context"
	"log/slog"
	"strings"
)

// TeeHandler forwards to inner and enqueues matching records.
type TeeHandler struct {
	inner slog.Handler
	store *Store
}

func NewTeeHandler(inner slog.Handler, store *Store) *TeeHandler {
	return &TeeHandler{inner: inner, store: store}
}

func (h *TeeHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *TeeHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.store != nil {
		if e, ok := entryFromRecord(r); ok {
			h.store.Enqueue(e)
		}
	}
	return h.inner.Handle(ctx, r)
}

func (h *TeeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &TeeHandler{inner: h.inner.WithAttrs(attrs), store: h.store}
}

func (h *TeeHandler) WithGroup(name string) slog.Handler {
	return &TeeHandler{inner: h.inner.WithGroup(name), store: h.store}
}

func entryFromRecord(r slog.Record) (Entry, bool) {
	msg := CapMessage(r.Message)
	attrs := collectAttrs(r)
	attrMap := AttrsToMap(attrs)

	level := r.Level.String()
	if msg == "http.access" {
		status := intFromAttrs(attrMap, "status")
		route, _ := attrMap["route"].(string)
		reqID, _ := attrMap["request_id"].(string)
		var st *int
		if status > 0 {
			st = &status
		}
		return Entry{
			RecordedAt: r.Time.UTC(),
			Kind:       "access",
			Level:      level,
			Message:    msg,
			RequestID:  reqID,
			Route:      route,
			Status:     st,
			Attrs:      attrMap,
		}, true
	}
	if r.Level >= slog.LevelError {
		reqID, _ := attrMap["request_id"].(string)
		if _, ok := attrMap["kind"]; !ok {
			attrMap["kind"] = "handler.error"
		}
		return Entry{
			RecordedAt: r.Time.UTC(),
			Kind:       "error",
			Level:      level,
			Message:    msg,
			RequestID:  reqID,
			Attrs:      attrMap,
		}, true
	}
	return Entry{}, false
}

func collectAttrs(r slog.Record) []slog.Attr {
	out := make([]slog.Attr, 0, 16)
	r.Attrs(func(a slog.Attr) bool {
		if dropKeyExact[strings.ToLower(a.Key)] {
			return true
		}
		out = append(out, a)
		return true
	})
	return out
}

func intFromAttrs(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

// WrapLogger inserts the tee under logx's context handler when possible.
func WrapLogger(log *slog.Logger, store *Store) *slog.Logger {
	h := log.Handler()
	if wrap, ok := h.(interface {
		WrapInner(func(slog.Handler) slog.Handler) slog.Handler
	}); ok {
		return slog.New(wrap.WrapInner(func(inner slog.Handler) slog.Handler {
			return NewTeeHandler(inner, store)
		}))
	}
	return slog.New(NewTeeHandler(h, store))
}
