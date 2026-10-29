package core

import (
	"context"
	"errors"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
)

func TestMapSnowflakeExecErrTable(t *testing.T) {
	cases := []struct {
		err  error
		code string
		st   int
	}{
		{context.DeadlineExceeded, "query_timeout", 408},
		{context.Canceled, "query_timeout", 408},
		{snowflake.ErrResponseTooLarge, "result_too_large", 413},
		{snowflake.MapAPIError(429, "000605", "busy"), "snowflake_busy", 429},
		{snowflake.MapAPIError(429, "", "rate limited"), "snowflake_busy", 429},
		{&snowflake.OAuthTokenError{HTTPStatus: 401, Code: "invalid_grant", Message: "x"}, "snowflake_auth_required", 401},
	}
	for _, tc := range cases {
		e := mapSnowflakeExecErr(tc.err)
		var api *Error
		if !errors.As(e, &api) {
			t.Fatalf("%v: not api error", tc.err)
		}
		if api.Code != tc.code || api.Status != tc.st {
			t.Fatalf("%v: got code=%s status=%d", tc.err, api.Code, api.Status)
		}
	}
}
