package snowflake

import (
	"encoding/json"
	"fmt"
	"strings"
)

// APIError is a mapped Snowflake SQL API failure.
type APIError struct {
	HTTPStatus    int
	SnowflakeCode string
	FluticsCode   string
	Message       string
	QueryID       string
}

func (e *APIError) Error() string {
	if e.SnowflakeCode != "" {
		return fmt.Sprintf("snowflake %s: %s", e.SnowflakeCode, e.Message)
	}
	return e.Message
}

// MapAPIError maps Snowflake codes to stable Flutics error codes.
func MapAPIError(httpStatus int, snowflakeCode, message string) *APIError {
	message = truncateMsg(strings.TrimSpace(message), 500)
	if message == "" {
		message = "snowflake request failed"
	}
	st := httpStatus
	if st == 0 {
		st = 502
	}
	flutics := "snowflake_unavailable"
	switch snowflakeCode {
	case "100001", "001003":
		st = 400
		flutics = "snowflake_syntax_error"
	case "390100", "390144", "390403", "003001":
		st = 403
		flutics = "snowflake_permission_denied"
	case "002003", "02000", "002043":
		if st == 404 || snowflakeCode == "002003" {
			st = 404
			flutics = "snowflake_object_not_found"
		} else {
			st = 400
			flutics = "snowflake_syntax_error"
		}
	case "000603", "000604":
		st = 408
		flutics = "query_timeout"
	case "000605":
		st = 429
		flutics = "snowflake_busy"
	case "390318", "390422":
		st = 401
		flutics = "snowflake_auth_failed"
	}
	if st == 429 && flutics == "snowflake_unavailable" {
		flutics = "snowflake_busy"
	}
	return &APIError{HTTPStatus: st, SnowflakeCode: snowflakeCode, FluticsCode: flutics, Message: message}
}

// WithQueryID attaches a Snowflake statement handle for error details.
func (e *APIError) WithQueryID(id string) *APIError {
	if e == nil {
		return nil
	}
	e.QueryID = strings.TrimSpace(id)
	return e
}

func safeHTTPMessage(status int, body []byte) string {
	body = trimBOM(body)
	var sr struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &sr) == nil {
		if sr.Message != "" {
			return sr.Message
		}
		if sr.Error != "" {
			return sr.Error
		}
		if sr.Code != "" {
			return sr.Code
		}
	}
	if status >= 500 {
		return "snowflake service error"
	}
	return "snowflake request failed"
}

func trimBOM(b []byte) []byte {
	return bytesTrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

func bytesTrimPrefix(b, prefix []byte) []byte {
	if len(b) >= len(prefix) && string(b[:len(prefix)]) == string(prefix) {
		return b[len(prefix):]
	}
	return b
}

// MapOAuthTokenError maps OAuth token endpoint failures.
func MapOAuthTokenError(httpStatus int, oauthErr, message string) error {
	message = truncateMsg(strings.TrimSpace(message), 500)
	if oauthErr == "invalid_grant" {
		return &OAuthTokenError{HTTPStatus: 401, Code: "invalid_grant", Message: message}
	}
	if httpStatus >= 500 || httpStatus == 0 {
		return &OAuthTokenError{HTTPStatus: 502, Code: "snowflake_unavailable", Message: message}
	}
	return MapAPIError(httpStatus, oauthErr, message)
}

// OAuthTokenError is returned for user OAuth refresh/exchange failures.
type OAuthTokenError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *OAuthTokenError) Error() string { return e.Message }
