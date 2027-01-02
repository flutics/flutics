package core

import (
	"context"
	"errors"

	"github.com/flutics/flutics/internal/auth"
)

// AuthPasswordHTTPError maps password-hash limiter errors to API errors.
func AuthPasswordHTTPError(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	if errors.Is(err, auth.ErrBusy) {
		return &Error{
			Status:     503,
			Code:       "overloaded",
			Msg:        "password operations are busy; try again shortly",
			RetryAfter: 2,
		}, true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return codedErr(408, "query_timeout", "request canceled"), true
	}
	return nil, false
}