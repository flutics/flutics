package snowflake

import "fmt"

// APIError is a mapped Snowflake SQL API failure.
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("snowflake %s: %s", e.Code, e.Message)
	}
	return e.Message
}

// MapAPIError maps Snowflake codes to stable Meadow error codes (HTTP status hints for core).
func MapAPIError(httpStatus int, code, message string) error {
	if message == "" {
		message = "snowflake request failed"
	}
	st := httpStatus
	if st == 0 {
		st = 502
	}
	switch code {
	case "100001", "002003", "002043":
		st = 400
	case "390100", "390144", "390403":
		st = 403
	case "000603", "000604":
		st = 408
	case "000605":
		st = 429
	}
	return &APIError{HTTPStatus: st, Code: code, Message: message}
}
