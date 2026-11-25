package core

import (
	"context"
	"encoding/base64"
	"os"
	"testing"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/orgdek"
	"github.com/flutics/flutics/internal/testdb"
)

func setCellKEK(t *testing.T) orgdek.KEK {
	t.Helper()
	kek, err := orgdek.EphemeralKEK()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLUTICS_CELL_MODE", "true")
	t.Setenv("FLUTICS_CELL_BASE_DOMAIN", "cells.example.com")
	t.Setenv("FLUTICS_CELL_MASTER_KEY", base64.StdEncoding.EncodeToString(kek.Current[:]))
	return kek
}

func TestOrgDEKBackfillAndRotate(t *testing.T) {
	setCellKEK(t)
	pool, cfg, st := testdb.Open(t, "org_dek")
	cfg.Cell.Mode = true
	cfg.Cell.BaseDomain = "cells.example.com"
	kek, _ := orgdek.LoadKEK()
	cfg.Cell.KEK = kek
	cfg.Cell.KEKConfigured = true
	s := New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	oid := org.DefaultID
	if err := s.EnsureOrgDEK(ctx, oid); err != nil {
		t.Fatal(err)
	}
	plain := []byte(`{"oidc.client_secret":"test-value-32chars-minimum!!"}`)
	encInst, err := s.Ring().Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `insert into flutics.instance_settings(key, config, secrets_enc, org_id)
		values ('storage', '{}', $1, $2) on conflict (key) do update set secrets_enc = excluded.secrets_enc`,
		encInst, oid.String())
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.BackfillOrgDEKs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("backfill orgs: %d", n)
	}
	var encBackfill []byte
	if err := pool.QueryRow(ctx, `select secrets_enc from flutics.instance_settings where key = 'storage'`).Scan(&encBackfill); err != nil {
		t.Fatal(err)
	}
	got, err := s.OpenOrg(org.WithContext(ctx, oid), oid, encBackfill)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(plain) {
		t.Fatal("open after backfill")
	}
	slug, _ := org.ParseSlug("default")
	if err := s.RotateOrgDEK(ctx, slug); err != nil {
		t.Fatal(err)
	}
	var encAfter []byte
	if err := pool.QueryRow(ctx, `select secrets_enc from flutics.instance_settings where key = 'storage'`).Scan(&encAfter); err != nil {
		t.Fatal(err)
	}
	got2, err := s.OpenOrg(org.WithContext(ctx, oid), oid, encAfter)
	if err != nil {
		t.Fatal(err)
	}
	if string(got2) != string(plain) {
		t.Fatal("open after rotate")
	}
	if err := s.RotateOrgDEK(ctx, slug); err != nil {
		t.Fatal("idempotent rotate")
	}
}

func TestRewrapKEK(t *testing.T) {
	old := setCellKEK(t)
	pool, cfg, st := testdb.Open(t, "org_dek_kek")
	s := New(pool, st, cfg)
	ctx := org.WithSystem(context.Background())
	if _, err := s.BackfillOrgDEKs(ctx); err != nil {
		t.Fatal(err)
	}
	newKEK, _ := orgdek.EphemeralKEK()
	t.Setenv("FLUTICS_CELL_MASTER_KEY", base64.StdEncoding.EncodeToString(newKEK.Current[:]))
	t.Setenv("FLUTICS_CELL_MASTER_KEY_PREVIOUS", base64.StdEncoding.EncodeToString(old.Current[:]))
	cfg2 := cfg
	cell, _ := config.LoadCell()
	cfg2.Cell = cell
	s2 := New(pool, nil, cfg2)
	n, err := s2.RewrapOrgDEKsWithKEK(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("rewrap: %d", n)
	}
}

func TestCellWithoutKEKFailsWrap(t *testing.T) {
	t.Setenv("FLUTICS_CELL_MODE", "true")
	t.Setenv("FLUTICS_CELL_BASE_DOMAIN", "cells.example.com")
	os.Unsetenv("FLUTICS_CELL_MASTER_KEY")
	pool, cfg, st := testdb.Open(t, "org_dek_no_kek")
	cfg.Cell.Mode = true
	s := New(pool, st, cfg)
	if s.OrgDEKs != nil {
		t.Fatal("expected no org dek store without KEK")
	}
}
