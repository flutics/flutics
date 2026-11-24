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
	return envFirst("FLUTICS_TEST_PG_URL", "FLUTICS_TEST_PG_URL")
}

// TestDatabaseURL returns the admin URL for the current make test-db run database.
func TestDatabaseURL() string {
	return envFirst("FLUTICS_TEST_DATABASE_URL", "FLUTICS_TEST_DATABASE_URL")
}

// TestPGTemplate returns the migration template database name when set.
func TestPGTemplate() string {
	return envFirst("FLUTICS_TEST_PG_TEMPLATE", "FLUTICS_TEST_PG_TEMPLATE")
}

// TestPGAppURL is the shared test Postgres app role URL (template db).
func TestPGAppURL() string {
	return envFirst("FLUTICS_TEST_PG_APP_URL", "FLUTICS_TEST_PG_APP_URL")
}

// AppURLForDatabase rewrites the app-role URL to connect to database db.
func AppURLForDatabase(db string) string {
	u := TestPGAppURL()
	if u == "" {
		return ""
	}
	return replaceDB(u, db)
}
