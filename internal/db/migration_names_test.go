package db

import (
	"strings"
	"testing"
)

// Migrations are tracked and applied by full file name (sorted), so two files
// sharing a number run fine, but renaming an applied one would re-run it. The
// known duplicates below are frozen; a new number must be unique so concurrent
// PRs notice the clash instead of both taking the next number.
var knownDuplicateMigrationNumbers = map[string]bool{"0038": true, "0069": true, "0070": true}

func TestMigrationNumbersAreUnique(t *testing.T) {
	names, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, n := range names {
		num, _, ok := strings.Cut(n, "_")
		if !ok || len(num) != 4 {
			t.Fatalf("migration %q must be named NNNN_description.sql", n)
		}
		if prev, dup := seen[num]; dup && !knownDuplicateMigrationNumbers[num] {
			t.Errorf("migration number %s used by both %s and %s", num, prev, n)
		}
		seen[num] = n
	}
}
