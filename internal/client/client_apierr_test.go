package client

import "testing"

func TestAPIErrorIncludesCode(t *testing.T) {
	e := &APIError{
		Status: 422,
		Msg:    "manifest is invalid: version required",
		Body: map[string]any{
			"error": map[string]any{"code": "unprocessable_entity", "message": "manifest is invalid: version required"},
		},
	}
	if got := e.Error(); got != "unprocessable_entity: manifest is invalid: version required (HTTP 422)" {
		t.Fatalf("Error() = %q", got)
	}
}
