package server

import (
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestEmailTestFailureStatus(t *testing.T) {
	if emailTestFailure(&core.TestResult{OK: true}) != nil || emailTestFailure(nil) != nil {
		t.Fatal("success must pass through")
	}
	e, ok := core.AsError(emailTestFailure(&core.TestResult{OK: false, Error: "554 5.5.1 Error: no valid recipients", Backend: "relay.example"}))
	if !ok || e.Status != 502 || e.Code != "email_test_failed" || e.Msg == "" {
		t.Fatalf("relay failure: %+v", e)
	}
	e, ok = core.AsError(emailTestFailure(&core.TestResult{OK: false, Error: "smtp tls must be starttls or implicit"}))
	if !ok || e.Status != 422 {
		t.Fatalf("config failure: %+v", e)
	}
}
