package testdb

import (
	"os"
	"strings"
)

func envFirst(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// TestPGURL returns the shared test Postgres admin URL on database postgres.
func TestPGURL() string {
	return envFirst("FLUTICS_TEST_PG_URL", "MEADOW_TEST_PG_URL")
}

// TestDatabaseURL returns the admin URL for the current make test-db run database.
func TestDatabaseURL() string {
	return envFirst("FLUTICS_TEST_DATABASE_URL", "MEADOW_TEST_DATABASE_URL")
}

// TestPGTemplate returns the migration template database name when set.
func TestPGTemplate() string {
	return envFirst("FLUTICS_TEST_PG_TEMPLATE", "MEADOW_TEST_PG_TEMPLATE")
}
