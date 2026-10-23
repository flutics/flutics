package config

import "testing"

func TestPgDumpDatabaseURL(t *testing.T) {
	c := Config{DatabaseURL: "postgres://runtime/db"}
	if c.PgDumpDatabaseURL() != "postgres://runtime/db" {
		t.Fatal("default")
	}
	c.AdminDatabaseURL = "postgres://admin/db"
	if c.PgDumpDatabaseURL() != "postgres://admin/db" {
		t.Fatal("admin")
	}
	c.BackupDatabaseURL = "postgres://backup/db"
	if c.PgDumpDatabaseURL() != "postgres://backup/db" {
		t.Fatal("backup")
	}
}
