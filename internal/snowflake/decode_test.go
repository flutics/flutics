package snowflake

import (
	"strings"
	"testing"
	"time"
)

func TestDecodeCellTable(t *testing.T) {
	dateWant := time.Unix(20089*86400, 0).UTC().Format("2006-01-02")
	cases := []struct {
		typ, in string
		scale   int
		want    any
	}{
		{"boolean", "true", 0, true},
		{"real", "1.5", 0, 1.5},
		{"fixed", "42", 0, int64(42)},
		{"fixed", "12.34", 2, 12.34},
		{"fixed", "9999999999999999999999999999999999999999", 0, "9999999999999999999999999999999999999999"},
		{"date", "20089", 0, dateWant},
		{"time", "12:34:56", 0, "12:34:56"},
		{"timestamp_ntz", "1700000000.123", 0, nil},
		{"binary", "DEADBEEF", 0, []byte{0xde, 0xad, 0xbe, 0xef}},
	}
	for _, tc := range cases {
		got := DecodeCell(tc.typ, tc.scale, tc.in)
		switch want := tc.want.(type) {
		case []byte:
			gb, ok := got.([]byte)
			if !ok || string(gb) != string(want) {
				t.Fatalf("%s: got %v want %v", tc.typ, got, want)
			}
		default:
			if tc.want == nil {
				gotS, ok := got.(string)
				if !ok || !strings.HasPrefix(gotS, "2023-11-14T22:13:20.12") {
					t.Fatalf("%s: got %v", tc.typ, got)
				}
				continue
			}
			if got != want {
				t.Fatalf("%s: got %v want %v", tc.typ, got, want)
			}
		}
	}
}

func TestMapAPIErrorTable(t *testing.T) {
	cases := []struct {
		code string
		st   int
		want string
	}{
		{"100001", 400, "snowflake_syntax_error"},
		{"390100", 403, "snowflake_permission_denied"},
		{"002003", 404, "snowflake_object_not_found"},
		{"000603", 408, "query_timeout"},
		{"000605", 429, "snowflake_busy"},
		{"390318", 401, "snowflake_auth_failed"},
	}
	for _, tc := range cases {
		e := MapAPIError(tc.st, tc.code, strings.Repeat("x", 600))
		if len(e.Message) > 504 {
			t.Fatalf("message not truncated: len=%d", len(e.Message))
		}
		if e.FluticsCode != tc.want || e.HTTPStatus != tc.st {
			t.Fatalf("%s: %+v", tc.code, e)
		}
	}
	e := MapAPIError(500, "", safeHTTPMessage(500, []byte{0, 1, 2, 3}))
	if strings.Contains(e.Message, "\x00") {
		t.Fatal("non-json body leaked")
	}
}
