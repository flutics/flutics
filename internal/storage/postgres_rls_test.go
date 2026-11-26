package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/db"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/storage"
	"github.com/flutics/flutics/internal/testdb"
)

func TestPostgresBlobsOrgRLS(t *testing.T) {
	admin, _, _ := testdb.Open(t, "blobs_rls")
	dbname := strings.Trim(admin.Config().ConnConfig.Database, `"`)
	sys := org.WithSystem(context.Background())
	orgA, err := org.ParseID("00000000-0000-0000-0000-000000000010")
	if err != nil {
		t.Fatal(err)
	}
	orgB, err := org.ParseID("00000000-0000-0000-0000-000000000002")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(sys, `insert into flutics.orgs (id, slug, name, status) values ($1,'acme-a','Acme A','active'),($2,'acme-b','Acme B','active') on conflict do nothing`, orgA.String(), orgB.String()); err != nil {
		t.Fatal(err)
	}
	admin.Close()

	appURL := testdb.AppURLForDatabase(dbname)
	if appURL == "" {
		t.Skip(testdb.NoDatabaseMsg)
	}
	pool, err := db.OpenWith(context.Background(), appURL, db.Options{OrgIsolation: true, CellMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	ctxA := org.WithContext(context.Background(), orgA)
	ctxB := org.WithContext(context.Background(), orgB)
	testdb.AssertNonSuperuser(t, pool, ctxA)
	testdb.AssertNonSuperuser(t, pool, ctxB)

	s, err := storage.OpenWith(storage.Config{Kind: storage.KindPostgres}, pool)
	if err != nil {
		t.Fatal(err)
	}
	key := "app-uuid/1.0.0/app.js"
	if err := s.Put(ctxA, key, []byte("export default function App(){}"), "text/javascript"); err != nil {
		t.Fatalf("put org A: %v", err)
	}
	if _, err := s.Get(ctxA, key); err != nil {
		t.Fatalf("get org A: %v", err)
	}
	var rowOrg string
	if err := pool.QueryRow(ctxA, `select org_id::text from flutics.blobs where key = $1`, key).Scan(&rowOrg); err != nil {
		t.Fatalf("select blob: %v", err)
	}
	if rowOrg != orgA.String() {
		t.Fatalf("org_id=%s", rowOrg)
	}
	if _, err := s.Get(ctxB, key); err == nil {
		t.Fatal("org B read org A blob")
	} else if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("org B get: %v", err)
	}
}
