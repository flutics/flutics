package snowflake

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// DecodeCell converts a Snowflake SQL API v2 cell string to a Go value (D6).
func DecodeCell(typ string, scale int, s string) any {
	switch strings.ToUpper(strings.TrimSpace(typ)) {
	case "BOOLEAN":
		return s == "true"
	case "REAL":
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
		return s
	case "FIXED":
		if scale > 0 {
			if f, err := strconv.ParseFloat(s, 64); err == nil {
				return f
			}
			return s
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		return s
	case "DATE":
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return time.Unix(n*86400, 0).UTC().Format("2006-01-02")
		}
		return s
	case "TIME":
		return s
	case "TIMESTAMP_NTZ", "TIMESTAMP_LTZ", "TIMESTAMP_TZ":
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			sec := int64(f)
			nsec := int64((f - float64(sec)) * 1e9)
			return time.Unix(sec, nsec).UTC().Format(time.RFC3339Nano)
		}
		return s
	case "VARIANT", "OBJECT", "ARRAY":
		var v any
		if json.Unmarshal([]byte(s), &v) == nil {
			return v
		}
		return s
	case "BINARY":
		if b, err := base64.StdEncoding.DecodeString(s); err == nil {
			return b
		}
		if b, err := hex.DecodeString(strings.NewReplacer(" ", "", "\n", "").Replace(s)); err == nil {
			return b
		}
		return s
	default:
		return s
	}
}

// decodeCell is kept for internal client use.
func decodeCell(typ string, scale int, s string) any {
	return DecodeCell(typ, scale, s)
}
