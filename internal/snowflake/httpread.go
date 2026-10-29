package snowflake

import (
	"errors"
	"io"
)

const (
	// DefaultMaxResponseBytes is the default cap on Snowflake/OAuth HTTP bodies.
	DefaultMaxResponseBytes = 8 << 20
	// ResponseReadSlack allows reading slightly past MaxBytes to detect overflow.
	ResponseReadSlack = 64 << 10
)

var ErrResponseTooLarge = errors.New("snowflake response too large")

// ReadResponseBody reads up to max+slack bytes from r.
func ReadResponseBody(r io.Reader, max int) ([]byte, error) {
	if max <= 0 {
		max = DefaultMaxResponseBytes
	}
	lim := int64(max) + ResponseReadSlack
	b, err := io.ReadAll(io.LimitReader(r, lim))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) >= lim {
		return nil, ErrResponseTooLarge
	}
	return b, nil
}

func truncateMsg(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
