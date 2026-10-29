package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/snowflake"
)

func mapSnowflakeExecErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return codedErr(408, "query_timeout", "query timed out")
	}
	if errors.Is(err, context.Canceled) {
		return codedErr(408, "query_timeout", "query canceled")
	}
	if errors.Is(err, snowflake.ErrResponseTooLarge) {
		return codedErr(413, "result_too_large", "Snowflake response exceeds size limit")
	}
	if errors.Is(err, snowflake.ErrResponseDecode) {
		return codedErr(502, "snowflake_unavailable", "Snowflake returned an unreadable response")
	}
	var tok *snowflake.OAuthTokenError
	if errors.As(err, &tok) {
		if tok.Code == "invalid_grant" {
			return codedErr(401, "snowflake_auth_required", "%s", tok.Message)
		}
		if tok.HTTPStatus >= 500 || tok.Code == "snowflake_unavailable" {
			return codedErr(502, "snowflake_unavailable", "%s", tok.Message)
		}
		return codedErr(tok.HTTPStatus, "snowflake_auth_failed", "%s", tok.Message)
	}
	var api *snowflake.APIError
	if errors.As(err, &api) {
		code := api.MeadowCode
		if code == "" {
			code = "snowflake_unavailable"
		}
		e := codedErr(api.HTTPStatus, code, "%s", api.Message)
		if api.QueryID != "" {
			e.Detail = map[string]any{"snowflake_query_id": api.QueryID}
		}
		return e
	}
	if strings.Contains(err.Error(), "no refresh token") {
		return codedErr(401, "snowflake_auth_required", "connect Snowflake OAuth first")
	}
	return codedErr(502, "snowflake_unavailable", "%s", err.Error())
}

func snowflakeAuthRequiredDetail(connID, returnPath string) map[string]any {
	q := url.Values{}
	if returnPath != "" {
		q.Set("return_to", returnPath)
	}
	connect := "/api/v1/me/snowflake/connections/" + connID + "/oauth/start"
	if enc := q.Encode(); enc != "" {
		connect += "?" + enc
	}
	return map[string]any{
		"connection_id": connID,
		"connect_url":   connect,
	}
}

func snowflakeBindArg(arg *manifest.Arg, v any) (snowflake.Bind, error) {
	if v == nil {
		return snowflake.Bind{Type: "TEXT", Value: nil}, nil
	}
	typ := strings.ToLower(strings.TrimSpace(arg.Type))
	switch typ {
	case "boolean":
		return snowflake.Bind{Type: "BOOLEAN", Value: strPtr(fmt.Sprint(v))}, nil
	case "number":
		return snowflake.Bind{Type: "REAL", Value: strPtr(fmt.Sprint(v))}, nil
	case "int", "bigint":
		return snowflake.Bind{Type: "FIXED", Value: strPtr(fmt.Sprint(v))}, nil
	case "date":
		return snowflake.Bind{Type: "DATE", Value: strPtr(fmt.Sprint(v))}, nil
	case "timestamp":
		return snowflake.Bind{Type: "TIMESTAMP_NTZ", Value: strPtr(fmt.Sprint(v))}, nil
	default:
		return snowflake.Bind{Type: "TEXT", Value: strPtr(fmt.Sprint(v))}, nil
	}
}

func strPtr(s string) *string { return &s }
