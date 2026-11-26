package main

import (
	"net/url"
	"testing"
)

func TestValidateOAuthCallbackIss(t *testing.T) {
	t.Parallel()
	expected := "https://acme.flutics.example.test"
	q, _ := url.ParseQuery("code=abc&state=s&iss=" + url.QueryEscape(expected))
	if err := validateOAuthCallbackIss(q, expected); err != nil {
		t.Fatal(err)
	}
	q, _ = url.ParseQuery("code=abc&state=s")
	if err := validateOAuthCallbackIss(q, expected); err != nil {
		t.Fatal("absent iss should be allowed:", err)
	}
	q, _ = url.ParseQuery("code=abc&state=s&iss=https%3A%2F%2Fother.example.test")
	if err := validateOAuthCallbackIss(q, expected); err == nil {
		t.Fatal("expected mismatch error")
	}
}
