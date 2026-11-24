package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/meadow-platform/meadow/internal/org"
)

// ApplyMigrations runs embedded migrations only when some are pending. migrateURL
// is the owner connection; when empty the app pool URL is used (self-host).
func ApplyMigrations(ctx context.Context, appPool *pgxpool.Pool, migrateURL string) error {
	pending, err := Pending(org.WithSystem(ctx), appPool)
	if err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	sys := org.WithSystem(ctx)
	url := strings.TrimSpace(migrateURL)
	if url == "" {
		return Migrate(sys, appPool)
	}
	mp, err := OpenWith(sys, url, Options{OrgIsolation: false})
	if err != nil {
		return fmt.Errorf("migrate database open: %w", err)
	}
	defer mp.Close()
	return Migrate(sys, mp)
}
