package main

import (
	"context"
	"fmt"
	"os"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: migrate-test-core <database-url>")
		os.Exit(2)
	}
	ctx := context.Background()
	pool, err := db.OpenWith(ctx, os.Args[1], db.Options{OrgIsolation: true})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defaultOrg, err := org.ParseID("00000000-0000-0000-0000-000000000001")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := rbac.EnsureBuiltins(org.WithContext(ctx, defaultOrg), pool); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
