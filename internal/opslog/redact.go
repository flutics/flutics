package opslog

import (
	"encoding/json"
	"log/slog"
	"strings"
	"unicode/utf8"
)

const (
	maxMessageRunes = 2000
	maxJSONBytes    = 8000
)

var secretKeySubstr = []string{
	"password", "secret", "token", "authorization", "cookie", "api_key", "apikey",
	"private_key", "credential", "set-cookie", "x-csrf",
}

var dropKeyExact = map[string]bool{
	"body": true, "request_body": true, "response_body": true,
	"payload": true, "raw_body": true,
}

// RedactAttr returns a copy safe for operator log storage.
func RedactAttr(a slog.Attr) slog.Attr {
	switch a.Value.Kind() {
	case slog.KindGroup:
		attrs := make([]slog.Attr, 0, len(a.Value.Group()))
		for _, ga := range a.Value.Group() {
			attrs = append(attrs, RedactAttr(ga))
		}
		return slog.Group(a.Key, groupToAny(attrs)...)
	case slog.KindLogValuer:
		return RedactAttr(slog.Attr{Key: a.Key, Value: a.Value.Resolve()})
	case slog.KindAny:
		return slog.Any(a.Key, redactAny(a.Key, a.Value.Any()))
	default:
		if shouldRedactKey(a.Key) {
			return slog.String(a.Key, "[redacted]")
		}
		if a.Value.Kind() == slog.KindString {
			return slog.String(a.Key, capString(a.Value.String(), maxJSONBytes))
		}
		return a
	}
}

func groupToAny(attrs []slog.Attr) []any {
	out := make([]any, 0, len(attrs)*2)
	for _, a := range attrs {
		out = append(out, a.Key, a.Value)
	}
	return out
}

func shouldRedactKey(key string) bool {
	lk := strings.ToLower(strings.TrimSpace(key))
	if dropKeyExact[lk] {
		return true
	}
	for _, sub := range secretKeySubstr {
		if strings.Contains(lk, sub) {
			return true
		}
	}
	return false
}

func redactAny(key string, v any) any {
	if shouldRedactKey(key) {
		return "[redacted]"
	}
	switch x := v.(type) {
	case string:
		return capString(x, maxJSONBytes)
	case []byte:
		return "[redacted]"
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if dropKeyExact[strings.ToLower(k)] || shouldRedactKey(k) {
				out[k] = "[redacted]"
				continue
			}
			out[k] = redactAny(k, val)
		}
		return capJSONValue(out)
	case []any:
		arr := make([]any, len(x))
		for i, val := range x {
			arr[i] = redactAny(key, val)
		}
		return capJSONValue(arr)
	default:
		return capJSONValue(v)
	}
}

func capString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	// Truncate on rune boundary within byte budget.
	n := 0
	for i := 0; i < len(s); {
		_, sz := utf8.DecodeRuneInString(s[i:])
		if n+sz > maxBytes {
			return s[:i] + "…"
		}
		n += sz
		i += sz
	}
	return s
}

func CapMessage(msg string) string {
	if utf8.RuneCountInString(msg) <= maxMessageRunes {
		return msg
	}
	var n int
	for i := range msg {
		if n >= maxMessageRunes {
			return msg[:i] + "…"
		}
		n++
	}
	return msg
}

func capJSONValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil || len(b) <= maxJSONBytes {
		return v
	}
	// Replace with truncated JSON string marker.
	return map[string]any{"_truncated": true, "bytes": len(b)}
}

// AttrsToMap flattens slog attrs into a JSON-friendly map (values redacted).
func AttrsToMap(attrs []slog.Attr) map[string]any {
	out := make(map[string]any)
	for _, a := range attrs {
		if dropKeyExact[strings.ToLower(a.Key)] {
			continue
		}
		a = RedactAttr(a)
		switch a.Value.Kind() {
		case slog.KindGroup:
			for _, ga := range a.Value.Group() {
				ga = RedactAttr(ga)
				out[ga.Key] = attrValue(ga)
			}
		default:
			out[a.Key] = attrValue(a)
		}
	}
	capped := capJSONValue(out)
	if m, ok := capped.(map[string]any); ok {
		return m
	}
	return out
}

func attrValue(a slog.Attr) any {
	switch a.Value.Kind() {
	case slog.KindString:
		return a.Value.String()
	case slog.KindInt64:
		return a.Value.Int64()
	case slog.KindUint64:
		return a.Value.Uint64()
	case slog.KindFloat64:
		return a.Value.Float64()
	case slog.KindBool:
		return a.Value.Bool()
	case slog.KindDuration:
		return a.Value.Duration().String()
	case slog.KindTime:
		return a.Value.Time().UTC().Format("2006-01-02T15:04:05.000Z")
	case slog.KindAny:
		return redactAny(a.Key, a.Value.Any())
	case slog.KindLogValuer:
		return attrValue(slog.Attr{Key: a.Key, Value: a.Value.Resolve()})
	default:
		return a.Value.String()
	}
}
