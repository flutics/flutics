package main

import (
	"errors"
	"net/url"
	"strings"
)

func validateOAuthCallbackIss(q url.Values, expectedIssuer string) error {
	iss := strings.TrimSpace(q.Get("iss"))
	if iss == "" {
		return nil
	}
	expected := strings.TrimSpace(expectedIssuer)
	if expected == "" {
		return nil
	}
	if iss != expected {
		return errors.New("oauth issuer mismatch")
	}
	return nil
}
