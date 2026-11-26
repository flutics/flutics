package server

import (
	"context"
	"log/slog"
	"net/url"
	"strings"

	"github.com/flutics/flutics/internal/core"
)

func oauthClientIDKind(clientID string) string {
	if core.IsOAuthCIMDClientID(clientID) {
		return "cimd_url"
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return "other"
	}
	if strings.HasPrefix(clientID, "flt_") || (len(clientID) <= 64 && !strings.Contains(clientID, "://")) {
		return "dcr_uuid"
	}
	return "other"
}

func oauthURLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func oauthLogAuthorize(ctx context.Context, clientID, redirectURI, result, reason string) {
	slog.InfoContext(ctx, "oauth authorize",
		"event", "oauth_authorize",
		"client_id_kind", oauthClientIDKind(clientID),
		"client_id_host", oauthURLHost(clientID),
		"redirect_uri_host", oauthURLHost(redirectURI),
		"result", result,
		"reason", reason,
	)
}

func oauthLogRegister(ctx context.Context, clientID, redirectURI, result, reason string) {
	slog.InfoContext(ctx, "oauth register",
		"event", "oauth_register",
		"client_id_kind", oauthClientIDKind(clientID),
		"client_id_host", oauthURLHost(clientID),
		"redirect_uri_host", oauthURLHost(redirectURI),
		"result", result,
		"reason", reason,
	)
}

func oauthLogToken(ctx context.Context, clientID, redirectURI, result, reason string) {
	slog.InfoContext(ctx, "oauth token",
		"event", "oauth_token",
		"client_id_kind", oauthClientIDKind(clientID),
		"client_id_host", oauthURLHost(clientID),
		"redirect_uri_host", oauthURLHost(redirectURI),
		"result", result,
		"reason", reason,
	)
}
