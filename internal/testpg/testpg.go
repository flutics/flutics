// Package testpg creates uniquely named, self-dropping databases for tests that
// need an empty database (migration tests). It imports no other flutics package,
// so both internal and external test packages of internal/db can use it.
package testpg

import (
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// prefix marks databases owned by this package; Create sweeps only these.
const prefix = "fxt_"

// staleAfter is how old a leftover database must be before another run drops it,
// so a concurrent run's live database is never removed. shortcut: a single test
// running longer than this loses its database to another run's sweep.
const staleAfter = time.Hour

// Create makes an empty database named fxt_<unix>_<random>_<label>, drops it when
// the test ends, first dropping leftovers from crashed runs, and returns its URL.
func Create(t *testing.T, adminURL, label string) string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("postgres not available: %v", err)
	}
	defer conn.Close(ctx)
	sweep(ctx, conn)
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	name := fmt.Sprintf("%s%d_%x_%s", prefix, time.Now().Unix(), b, label)
	if len(name) > 63 {
		name = name[:63]
	}
	if _, err := conn.Exec(ctx, `create database `+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), adminURL)
		if err != nil {
			t.Errorf("drop %s: %v", name, err)
			return
		}
		defer c.Close(context.Background())
		// Our own pool's backends exit asynchronously after Close, so a drop can
		// hit "is being accessed by other users" for a few seconds. Retry, then
		// end the sessions on this test's own database (never another, and never
		// a FORCE drop), so one slow backend cannot fail a test that passed.
		var err2 error
		for i := 0; i < 50; i++ {
			if _, err2 = c.Exec(context.Background(), `drop database if exists `+pgx.Identifier{name}.Sanitize()); err2 == nil {
				return
			}
			_, _ = c.Exec(context.Background(), `select pg_terminate_backend(pid) from pg_stat_activity where datname = $1 and pid <> pg_backend_pid()`, name)
			time.Sleep(100 * time.Millisecond)
		}
		t.Errorf("drop %s: %v", name, err2)
	})
	return URLFor(adminURL, name)
}

// URLFor returns adminURL pointed at database name.
func URLFor(adminURL, name string) string {
	q := ""
	if i := strings.Index(adminURL, "?"); i >= 0 {
		adminURL, q = adminURL[:i], adminURL[i:]
	}
	return adminURL[:strings.LastIndex(adminURL, "/")+1] + name + q
}

// sweep drops our databases older than staleAfter. Failures are ignored: a
// database owned by another role, or still in use, is not ours to remove.
func sweep(ctx context.Context, conn *pgx.Conn) {
	rows, err := conn.Query(ctx, `select datname from pg_database where datname like 'fxt\_%'`)
	if err != nil {
		return
	}
	var stale []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) != nil {
			continue
		}
		ts, _, _ := strings.Cut(strings.TrimPrefix(n, prefix), "_")
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil && time.Since(time.Unix(sec, 0)) > staleAfter {
			stale = append(stale, n)
		}
	}
	rows.Close()
	for _, n := range stale {
		_, _ = conn.Exec(ctx, `drop database if exists `+pgx.Identifier{n}.Sanitize())
	}
}
