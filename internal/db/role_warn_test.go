package db_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/testdb"
)

func TestWarnDatabaseRole(t *testing.T) {
	pool, _, _ := testdb.Open(t, "role_warn")
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db.WarnDatabaseRole(context.Background(), pool, false, log)
	var bypasses bool
	if err := pool.QueryRow(context.Background(), `select rolsuper or rolbypassrls from pg_roles where rolname = current_user`).Scan(&bypasses); err != nil {
		t.Fatal(err)
	}
	if warned := strings.Contains(buf.String(), "bypasses row-level security"); warned != bypasses {
		t.Fatalf("warned=%v, role bypasses RLS=%v, log: %s", warned, bypasses, buf.String())
	}
}
