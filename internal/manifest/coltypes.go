package manifest

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var numericRe = regexp.MustCompile(`^numeric\((\d{1,2}),\s*(\d{1,2})\)$`)

// ColumnTypes lists the manifest column types.
var ColumnTypes = []string{"text", "int", "bigint", "number", "numeric(p,s)", "boolean", "date", "timestamp", "uuid", "json", "enum", "user", "ref", "file"}

// ArgTypes lists the argument types for queries and actions.
var ArgTypes = []string{"text", "int", "bigint", "number", "boolean", "date", "timestamp", "uuid", "json", "enum", "user", "file"}

// PGType maps a manifest type to a Postgres type.
func PGType(t string) (string, bool) {
	switch t {
	case "text", "enum":
		return "text", true
	case "int":
		return "integer", true
	case "bigint":
		return "bigint", true
	case "number":
		return "numeric", true
	case "boolean", "bool":
		return "boolean", true
	case "date":
		return "date", true
	case "timestamp":
		return "timestamptz", true
	case "uuid", "user", "ref", "file":
		return "uuid", true
	case "json":
		return "jsonb", true
	}
	if m := numericRe.FindStringSubmatch(t); m != nil {
		p, _ := strconv.Atoi(m[1])
		s, _ := strconv.Atoi(m[2])
		if p >= 1 && s <= p {
			return fmt.Sprintf("numeric(%d,%d)", p, s), true
		}
	}
	return "", false
}

// argPGType is the cast used for bound parameters ("int" args become bigint for safety).
func argPGType(t string) string {
	switch t {
	case "int", "bigint":
		return "bigint"
	}
	pt, ok := PGType(t)
	if !ok {
		return "text"
	}
	if strings.HasPrefix(pt, "numeric(") {
		return "numeric"
	}
	return pt
}

// ArgPGType exposes argPGType.
func ArgPGType(t string) string { return argPGType(t) }

const maxNumberLen = 1000

// bigNumber parses a decimal literal with far more precision than a float64.
func bigNumber(s string) (*big.Float, bool) {
	x, _, err := big.ParseFloat(s, 10, 256, big.ToNearestEven)
	return x, err == nil
}

func isNumericType(t string) bool {
	return t == "int" || t == "bigint" || t == "number" || numericRe.MatchString(t)
}

// Coerce validates a client value for an argument and returns its text encoding
// (nil for SQL NULL). All parameters are sent as text and cast server-side.
func (a *Arg) Coerce(v any) (*string, error) {
	if v == nil {
		if a.Default != nil {
			v = a.Default
		} else if a.Optional {
			return nil, nil
		} else {
			return nil, fmt.Errorf("argument %q is required", a.Name)
		}
	}
	s := func(x string) *string { return &x }
	// exact is a number's literal text (event payloads), kept so that large
	// values are not rounded through float64.
	exact := ""
	switch a.Type {
	case "text", "enum", "":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a string", a.Name)
		}
		if a.MaxLength > 0 && len([]rune(str)) > a.MaxLength {
			return nil, fmt.Errorf("argument %q exceeds max length %d", a.Name, a.MaxLength)
		}
		if len(str) > 100000 {
			return nil, fmt.Errorf("argument %q is too long", a.Name)
		}
		if len(a.Values) > 0 {
			ok := false
			for _, ev := range a.Values {
				if ev == str {
					ok = true
				}
			}
			if !ok {
				return nil, fmt.Errorf("argument %q must be one of %s", a.Name, strings.Join(a.Values, ", "))
			}
		}
		return s(str), nil
	case "int", "bigint", "number":
		var f float64
		switch x := v.(type) {
		case float64:
			f = x
		case int:
			f = float64(x)
		case int64:
			f = float64(x)
		case json.Number:
			ff, err := x.Float64()
			if err != nil {
				return nil, fmt.Errorf("argument %q must be a number", a.Name)
			}
			f, exact = ff, x.String()
		case string:
			ff, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
			if err != nil {
				return nil, fmt.Errorf("argument %q must be a number", a.Name)
			}
			f = ff
		default:
			return nil, fmt.Errorf("argument %q must be a number", a.Name)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("argument %q must be a finite number", a.Name)
		}
		if a.Type != "number" && f != math.Trunc(f) {
			return nil, fmt.Errorf("argument %q must be an integer", a.Name)
		}
		below := func(limit float64) bool { return f < limit }
		above := func(limit float64) bool { return f > limit }
		var x *big.Float // the literal, when there is one
		if exact != "" {
			// big parsing is quadratic in the length.
			if len(exact) > maxNumberLen {
				return nil, fmt.Errorf("argument %q is too long", a.Name)
			}
			var ok bool
			if x, ok = bigNumber(exact); !ok {
				return nil, fmt.Errorf("argument %q must be a number", a.Name)
			}
			// A fractional limit means its decimal text, not the nearest binary
			// fraction; a whole one is the float itself.
			cmp := func(limit float64) int {
				l := big.NewFloat(limit)
				if limit != math.Trunc(limit) {
					l, _ = bigNumber(strconv.FormatFloat(limit, 'g', -1, 64))
				}
				return x.Cmp(l)
			}
			below = func(limit float64) bool { return cmp(limit) < 0 }
			above = func(limit float64) bool { return cmp(limit) > 0 }
		}
		if a.Min != nil && below(*a.Min) {
			return nil, fmt.Errorf("argument %q must be >= %v", a.Name, *a.Min)
		}
		if a.Max != nil && above(*a.Max) {
			return nil, fmt.Errorf("argument %q must be <= %v", a.Name, *a.Max)
		}
		if x != nil && a.Type != "number" {
			// Format from the literal: int64(f) rounds large integers.
			if !x.IsInt() {
				return nil, fmt.Errorf("argument %q must be an integer", a.Name)
			}
			i, _ := x.Int(nil)
			if !i.IsInt64() {
				return nil, fmt.Errorf("argument %q is out of range", a.Name)
			}
			return s(i.String()), nil
		}
		if x != nil {
			// Keep the literal only when the float form would lose digits.
			if short, ok := bigNumber(strconv.FormatFloat(f, 'f', -1, 64)); !ok || short.Cmp(x) != 0 {
				return s(exact), nil
			}
		}
		if a.Type == "number" {
			return s(strconv.FormatFloat(f, 'f', -1, 64)), nil
		}
		return s(strconv.FormatInt(int64(f), 10)), nil
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a boolean", a.Name)
		}
		return s(strconv.FormatBool(b)), nil
	case "date":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be a date (YYYY-MM-DD)", a.Name)
		}
		if len(str) > 10 {
			str = str[:10]
		}
		if _, err := time.Parse("2006-01-02", str); err != nil {
			return nil, fmt.Errorf("argument %q must be a date (YYYY-MM-DD)", a.Name)
		}
		return s(str), nil
	case "timestamp":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("argument %q must be an RFC 3339 timestamp", a.Name)
		}
		if _, err := time.Parse(time.RFC3339, str); err != nil {
			return nil, fmt.Errorf("argument %q must be an RFC 3339 timestamp", a.Name)
		}
		return s(str), nil
	case "uuid", "user":
		str, ok := v.(string)
		if !ok || !uuidRe.MatchString(str) {
			return nil, fmt.Errorf("argument %q must be a UUID", a.Name)
		}
		return s(strings.ToLower(str)), nil
	case "json":
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("argument %q must be JSON", a.Name)
		}
		return s(string(b)), nil
	}
	return nil, fmt.Errorf("argument %q has unsupported type %q", a.Name, a.Type)
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// RateLimit parses "60/min" style limits into (count, per seconds).
func ParseRate(s string) (int, int, error) {
	if s == "" {
		return 0, 0, nil
	}
	parts := strings.Split(strings.TrimSpace(s), "/")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("rate limit %q must look like 60/min", s)
	}
	n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || n <= 0 || n > 100000 {
		return 0, 0, fmt.Errorf("rate limit %q has an invalid count", s)
	}
	switch strings.TrimSpace(parts[1]) {
	case "s", "sec", "second":
		return n, 1, nil
	case "m", "min", "minute":
		return n, 60, nil
	case "h", "hour":
		return n, 3600, nil
	}
	return 0, 0, fmt.Errorf("rate limit %q must use sec, min or hour", s)
}
