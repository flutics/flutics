package core

import (
	"context"
	"errors"

	"github.com/flutics/flutics/internal/auth"
)

// PasswordError maps an error from hashing or checking a password to an API error.
func PasswordError(err error) error {
	switch {
	case errors.Is(err, auth.ErrBusy):
		return &Error{Status: 503, Code: "overloaded", Msg: "too many sign-ins at once; try again in a few seconds", RetryAfter: 2}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return codedErr(408, "query_timeout", "request canceled")
	}
	return errf(400, "%v", err)
}
