package db

import (
	"os"
	"strings"
	"testing"
)

func testAdminURL(t *testing.T) string {
	t.Helper()
	for _, k := range []string{"FLUTICS_TEST_DATABASE_URL", "FLUTICS_TEST_DATABASE_URL"} {
		if u := strings.TrimSpace(os.Getenv(k)); u != "" {
			return u
		}
	}
	t.Skip("flutics-testdb: no database")
	return ""
}
