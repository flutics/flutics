package server

// ErrorMessageFromJSON extracts a human-readable message from an API error body.
func ErrorMessageFromJSON(body map[string]any) string {
	if body == nil {
		return ""
	}
	switch v := body["error"].(type) {
	case string:
		return v
	case map[string]any:
		if s, _ := v["message"].(string); s != "" {
			return s
		}
	}
	return ""
}
