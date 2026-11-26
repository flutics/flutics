package storage_test

import (
	"context"
	"errors"
	"testing"

	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/testdb"
)

func TestPostgres(t *testing.T) {
	pool, _, _ := testdb.Open(t, "storage")
	ctx := org.WithContext(context.Background(), org.DefaultID)
	if _, err := storage.Open(storage.Config{Kind: storage.KindPostgres}); err == nil {
		t.Fatal("Open without a database should fail for postgres storage")
	}
	s, err := storage.OpenWith(storage.Config{Kind: storage.KindPostgres}, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "app-1/1.0.0/app.js", []byte("console.log(1)"), "text/javascript"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "app-1/1.0.0/app.js", []byte("console.log(2)"), "text/javascript"); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Get(ctx, "app-1/1.0.0/app.js"); err != nil || string(b) != "console.log(2)" {
		t.Fatalf("get: %q %v", b, err)
	}
	if _, err := s.Get(ctx, "missing/key"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.Delete(ctx, "app-1/1.0.0/app.js"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "app-1/1.0.0/app.js"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("deleted key still readable: %v", err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}
}
