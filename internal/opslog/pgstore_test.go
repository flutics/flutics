package opslog

import (
	"context"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func TestPGStoreQueryJoinsMatchedError(t *testing.T) {
	pool, _, _ := testdb.Open(t, "opslog")
	ctx := org.WithSystem(context.Background())
	store := NewStore(pool, 7, nil)
	store.Start(ctx)
	t.Cleanup(func() { time.Sleep(200 * time.Millisecond) })

	req := "req-join-1"
	st := 500
	store.Enqueue(Entry{
		RecordedAt: time.Now().UTC(),
		Kind:       "access",
		Level:      "INFO",
		Message:    "http.access",
		RequestID:  req,
		Route:      "GET /api/v1/x",
		Status:     &st,
		Attrs:      map[string]any{"method": "GET", "status": 500},
	})
	store.Enqueue(Entry{
		RecordedAt: time.Now().UTC(),
		Kind:       "error",
		Level:      "ERROR",
		Message:    "handler failure",
		RequestID:  req,
		Attrs:      map[string]any{"err": "boom"},
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		rows, err := store.QueryAccess(ctx, QueryFilter{RequestID: req, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) >= 1 && rows[0].MatchedError != nil {
			if rows[0].MatchedError.Message != "handler failure" {
				t.Fatalf("matched: %#v", rows[0].MatchedError)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for rows")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
