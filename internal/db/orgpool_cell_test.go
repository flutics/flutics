package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/meadow-platform/meadow/internal/db"
	"github.com/meadow-platform/meadow/internal/org"
	"github.com/meadow-platform/meadow/internal/testdb"
)

func TestCellModeRequiresOrgOnRequestPath(t *testing.T) {
	admin, _, _ := testdb.Open(t, "orgpool_cell")
	dbname := admin.Config().ConnConfig.Database
	admin.Close()
	appURL := testdb.AppURLForDatabase(dbname)
	if appURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	p, err := db.OpenWith(context.Background(), appURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var one int
	if err := p.QueryRow(org.WithSystem(context.Background()), `select 1`).Scan(&one); err != nil {
		t.Fatalf("system ping: %v", err)
	}
	qctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := p.Acquire(qctx)
	if err == nil {
		conn.Release()
		t.Fatal("expected acquire failure without org")
	}
}
