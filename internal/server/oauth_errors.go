package server

import (
	"encoding/json"
	"net/http"

	"github.com/meadow-platform/meadow/internal/core"
)

func writeOAuthTokenError(w http.ResponseWriter, status int, code, desc string, wwwBasic bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Content-Type", "application/json")
	if wwwBasic {
		w.Header().Set("WWW-Authenticate", `Basic realm="oauth"`)
	}
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": desc})
}

func oauthErrFromCore(err error) (status int, code, desc string, wwwBasic bool) {
	if e, ok := core.AsError(err); ok {
		desc = e.Msg
		switch e.Msg {
		case "invalid client":
			return 401, "invalid_client", desc, true
		case "unsupported grant_type":
			return 400, "unsupported_grant_type", desc, false
		case "invalid authorization code", "authorization code mismatch", "authorization code expired", "authorization code already used", "invalid code_verifier":
			return 400, "invalid_grant", desc, false
		case "refresh token reuse detected", "refresh token expired", "invalid refresh token":
			return 400, "invalid_grant", desc, false
		default:
			if stringsHasPrefix(desc, "unsupported scope") {
				return 400, "invalid_scope", desc, false
			}
			return e.Status, "invalid_request", desc, false
		}
	}
	return 400, "invalid_request", "request failed", false
}

func stringsHasPrefix(s, p string) bool {
	return len(s) >= len(p) && s[:len(p)] == p
}
