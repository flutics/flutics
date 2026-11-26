package server

import (
	"errors"
	"strings"
	"testing"
)

func TestCpInviteWarningStatuses(t *testing.T) {
	tests := []struct {
		status  int
		err     error
		contain string
	}{
		{status: 401, err: errors.New("x"), contain: "admin token"},
		{status: 404, err: errors.New("x"), contain: "not registered"},
		{status: 503, err: errors.New("x"), contain: "did not respond"},
		{status: 0, err: errors.New("control plane admin API is not configured"), contain: "not configured"},
		{status: 500, err: errors.New("internal"), contain: "enrollment link"},
	}
	for _, tc := range tests {
		msg := cpInviteWarning(tc.status, tc.err)
		if !strings.Contains(msg, "User added") || !strings.Contains(msg, tc.contain) {
			t.Fatalf("status %d: %q", tc.status, msg)
		}
	}
}
