package config

import "strings"

// PgDumpDatabaseURL returns the connection string for logical backups (pg_dump).
// The role must bypass FORCE row-level security; the runtime DATABASE_URL often cannot.
func (c Config) PgDumpDatabaseURL() string {
	if u := strings.TrimSpace(c.BackupDatabaseURL); u != "" {
		return u
	}
	if u := strings.TrimSpace(c.AdminDatabaseURL); u != "" {
		return u
	}
	return c.DatabaseURL
}
