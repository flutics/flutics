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
		if e.OAuthCode != "" {
			return e.Status, e.OAuthCode, desc, e.OAuthCode == "invalid_client"
		}
		if e.Status >= 500 {
			return e.Status, "server_error", desc, false
		}
		return e.Status, "invalid_request", desc, false
	}
	return 500, "server_error", "internal server error", false
}

func writeOAuthErr(w http.ResponseWriter, err error) {
	st, code, desc, basic := oauthErrFromCore(err)
	writeOAuthTokenError(w, st, code, desc, basic)
}
