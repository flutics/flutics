package core

import (
	"bytes"
	"os"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/manifest"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/testdb"
)

func TestVerifyFileToken(t *testing.T) {
	secret := "test-secret"
	id := "550e8400-e29b-41d4-a716-446655440000"
	exp := time.Now().Add(5 * time.Minute)
	sig := signFileToken(secret, id, exp, 0)
	if !verifyFileToken(secret, id, exp.Unix(), sig, 0) {
		t.Fatal("expected valid signature")
	}
	if verifyFileToken(secret, id, exp.Unix(), sig+"tamper", 0) {
		t.Fatal("expected invalid signature")
	}
	if verifyFileToken(secret, id, exp.Add(-time.Hour).Unix(), sig, 0) {
		t.Fatal("expected expired signature")
	}
}

func TestSniffMIMEAudioWebM(t *testing.T) {
	data := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x9f}
	ct, err := sniffMIME(data, "x.webm", []string{"audio/webm"}, []string{"webm"})
	if err != nil || ct != "audio/webm" {
		t.Fatalf("sniff: %q %v", ct, err)
	}
	if _, err := sniffMIME(data, "x.txt", []string{"audio/webm"}, []string{"webm"}); err == nil {
		t.Fatal("expected extension rejection")
	}
}

func TestStageUploadRoundTripPostgresChunks(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "upload_pg")
	s := New(pool, st, cfg)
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
	co, err := s.CreateUser(ctx, org, "upload-co@t.test", "co", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, ws.ID, co.ID, "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubjectRoles(ctx, ws.ID, "user", co.ID, []string{s.BuiltinRoleID(ctx, "Owner")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubjectRoles(ctx, ws.ID, "user", owner.ID, []string{s.BuiltinRoleID(ctx, "Builder")}); err != nil {
		t.Fatal(err)
	}
	if err := s.GrantInstanceAdmin(ctx, owner.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	perms, err := rbac.Effective(ctx, pool, owner.ID, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	yaml, err := os.ReadFile("../server/testdata/linkfixture-publisher/flutics.yaml")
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
		AllowRawSQL:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := manifest.MergeUploadPolicy(nil, &manifest.Arg{
		Type: "file", MimeTypes: []string{"audio/webm"}, Extensions: []string{"webm"},
		MaxBytes: 8388608, MaxFilesPerActor: 10, AllowInternal: true,
	}, "24h")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte{0x1a, 0x45, 0xdf, 0xa3}
	id, err := s.LoadIdentity(ctx, owner.ID, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	uploadID, err := s.StageUpload(ctx, pr.App.ID, "save_answer", "file_id", "a.webm", "application/octet-stream", bytes.NewReader(payload), policy, id)
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(10 * time.Minute)
	sig := signFileToken(cfg.Secret, uploadID, exp, 1)
	got, ct, err := s.OpenSignedUpload(ctx, uploadID, exp.Unix(), sig)
	if err != nil {
		t.Fatal(err)
	}
	if ct != "audio/webm" || !bytes.Equal(got, payload) {
		t.Fatalf("round trip: ct=%q body=%q", ct, got)
	}
	var n int
	if err := pool.QueryRow(ctx, `select count(*) from flutics.app_upload_chunks where upload_id = $1`, uploadID).Scan(&n); err != nil || n == 0 {
		t.Fatalf("chunks: %d %v", n, err)
	}
}

func TestUploadSignedFileURLWrongApp(t *testing.T) {
	pool, cfg, st := testdb.Open(t, "upload_wrong_app")
	s := New(pool, st, cfg)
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
	co, err := s.CreateUser(ctx, org, "upload-wa-co@t.test", "co", "password-123", "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, ws.ID, co.ID, "local"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubjectRoles(ctx, ws.ID, "user", co.ID, []string{s.BuiltinRoleID(ctx, "Owner")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSubjectRoles(ctx, ws.ID, "user", owner.ID, []string{s.BuiltinRoleID(ctx, "Builder")}); err != nil {
		t.Fatal(err)
	}
	if err := s.GrantInstanceAdmin(ctx, owner.ID, owner.ID); err != nil {
		t.Fatal(err)
	}
	perms, err := rbac.Effective(ctx, pool, owner.ID, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	pubYAML, err := os.ReadFile("../server/testdata/linkfixture-publisher/flutics.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prPub, err := s.Publish(ctx, PublishInput{
		WorkspaceID: ws.ID, ManifestYAML: pubYAML, Bundle: []byte("export default function App(){return null}"),
		ActorID: owner.ID, Perms: perms, Trigger: "test", AllowRawSQL: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hwYAML, err := os.ReadFile("../server/testdata/linkfixture/flutics.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prHw, err := s.Publish(ctx, PublishInput{
		WorkspaceID: ws.ID, ManifestYAML: hwYAML, Bundle: []byte("export default function App(){return null}"),
		ActorID: owner.ID, Perms: perms, Trigger: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := manifest.MergeUploadPolicy(nil, &manifest.Arg{
		Type: "file", MimeTypes: []string{"audio/webm"}, Extensions: []string{"webm"},
		MaxBytes: 8388608, MaxFilesPerActor: 10, AllowInternal: true,
	}, "24h")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.LoadIdentity(ctx, owner.ID, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte{0x1a, 0x45, 0xdf, 0xa3}
	uploadID, err := s.StageUpload(ctx, prPub.App.ID, "save_answer", "file_id", "a.webm", "application/octet-stream", bytes.NewReader(payload), policy, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SignedFileURL(ctx, prHw.App.ID, uploadID, id); err != ErrNotFound {
		t.Fatalf("wrong app: got %v, want ErrNotFound", err)
	}
}
