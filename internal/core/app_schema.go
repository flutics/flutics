package core

import (
	"strings"

	"github.com/google/uuid"
)

// WorkspaceID is a workspace UUID string from flutics.workspaces.id.
type WorkspaceID string

// AppSlug is the per-workspace app slug from flutics.apps.slug.
type AppSlug string

// AppSchemaName is the Postgres schema for an app (app_ + 32 hex uuid, ≤63 chars).
func AppSchemaName(appID string) (string, error) {
	id, err := uuid.Parse(appID)
	if err != nil {
		return "", errf(400, "invalid app id")
	}
	return "app_" + strings.ReplaceAll(id.String(), "-", ""), nil
}

// AppRuntimeRole is the per-app restricted role (schema + "_rt").
func AppRuntimeRole(schema string) string { return schema + "_rt" }
