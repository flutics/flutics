package storage

import "testing"

func TestIsPostgres(t *testing.T) {
	if IsPostgres(&Local{Dir: t.TempDir()}) {
		t.Fatal("local is not postgres")
	}
	if IsPostgres(NewDynamic(&Local{Dir: t.TempDir()})) {
		t.Fatal("dynamic local is not postgres")
	}
	pg := &Postgres{}
	if !IsPostgres(pg) || !IsPostgres(NewDynamic(pg)) {
		t.Fatal("postgres backend not detected")
	}
}
