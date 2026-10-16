package core

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/flutics/meadow/internal/rbac"
	"github.com/flutics/meadow/internal/storage"
	"github.com/flutics/meadow/internal/testdb"
)

func TestVerifyFileToken(t *testing.T) {
	secret := "test-secret"
	id := "550e8400-e29b-41d4-a716-446655440000"
	exp := time.Now().Add(5 * time.Minute)
	sig := signFileToken(secret, id, exp)
	if !verifyFileToken(secret, id, exp.Unix(), sig) {
		t.Fatal("expected valid signature")
	}
	if verifyFileToken(secret, id, exp.Unix(), sig+"tamper") {
		t.Fatal("expected invalid signature")
	}
	if verifyFileToken(secret, id, exp.Add(-time.Hour).Unix(), sig) {
		t.Fatal("expected expired signature")
	}
}

func TestStageUploadRoundTripPostgresStorage(t *testing.T) {
	pool, cfg, _ := testdb.Open(t, "upload_pg")
	store, err := storage.OpenWith(storage.Config{Kind: storage.KindPostgres}, pool)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Storage = storage.KindPostgres
	s := New(pool, store, cfg)
	org, err := s.DefaultOrgID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.CreateUser(ctx, org, "owner@t.test", "owner", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.CreateWorkspace(ctx, org, "WS", "ws-up", owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, ws.ID, owner.ID, "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubjectRoles(ctx, ws.ID, "user", owner.ID, []string{s.BuiltinRoleID(ctx, "Builder")}); err != nil {
		t.Fatal(err)
	}
	perms, err := rbac.Effective(ctx, pool, owner.ID, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	yaml, err := os.ReadFile("../../examples/homework-teacher/meadow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	pr, err := s.Publish(ctx, PublishInput{
		WorkspaceID:  ws.ID,
		ManifestYAML: yaml,
		Bundle:       []byte("export default function App(){return null}"),
		ActorID:      owner.ID,
		Perms:        perms,
		Trigger:      "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte{0x1a, 0x45, 0xdf, 0xa3}
	uploadID, err := s.StageUpload(ctx, pr.App.ID, "audio_file_id", "audio/webm", bytes.NewReader(payload), 0, []string{"audio/webm"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(10 * time.Minute)
	sig := signFileToken(cfg.Secret, uploadID, exp)
	got, ct, err := s.OpenSignedUpload(ctx, uploadID, cfg.Secret, exp.Unix(), sig)
	if err != nil {
		t.Fatal(err)
	}
	if ct != "audio/webm" || !bytes.Equal(got, payload) {
		t.Fatalf("round trip: ct=%q body=%q", ct, got)
	}
	var n int
	if err := pool.QueryRow(ctx, `select 1 from meadow.blobs where key like 'app-uploads/%'`).Scan(&n); err != nil {
		t.Fatalf("blob not in postgres storage: %v", err)
	}
}
