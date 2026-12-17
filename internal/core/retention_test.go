package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/auth"
)

func retentionFromMap(m map[string]any) RetentionConfig {
	b, _ := json.Marshal(m)
	var c RetentionConfig
	json.Unmarshal(b, &c)
	return c
}

func TestRetentionJobJoinsErrors(t *testing.T) {
	f := setup(t)
	old := time.Now().Add(-100 * 24 * time.Hour)
	newer := time.Now().Add(-2 * 24 * time.Hour)
	var appID *string
	_, err := f.s.DB.Exec(ctx, `insert into flutics.webhook_deliveries(app_id, action_id, status, at) values
		($1, 'ret-old', 200, $2), ($1, 'ret-new', 200, $3)`, appID, old, newer)
	must(t, err)
	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: toMap(RetentionConfig{
		EventsDays: 90, WebhookDeliveriesDays: 30, AuditDays: 0,
	})}, f.owner.ID)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `alter table flutics.events rename to events_retention_err_test`)
	if err != nil {
		t.Fatalf("rename events: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.s.DB.Exec(context.Background(), `alter table flutics.events_retention_err_test rename to events`)
	})
	err = f.s.RetentionJob(ctx)
	if err == nil {
		t.Fatal("expected combined prune error")
	}
	if err.Error() == "" || !containsAll(err.Error(), "events") {
		t.Fatalf("error should mention events: %v", err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.webhook_deliveries where action_id = 'ret-old'`).Scan(&n))
	if n != 0 {
		t.Fatalf("webhook prune should continue after events failure, old row count %d", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.webhook_deliveries where action_id = 'ret-new'`).Scan(&n))
	if n != 1 {
		t.Fatalf("webhook prune removed too much: %d", n)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
}

func TestRetentionPruneTables(t *testing.T) {
	f := setup(t)
	old := time.Now().Add(-100 * 24 * time.Hour)
	newer := time.Now().Add(-2 * 24 * time.Hour)
	var appID *string
	_, err := f.s.DB.Exec(ctx, `insert into flutics.events(id, workspace_id, type, payload, created_at) values
		(gen_random_uuid(), $1, 'test.old', '{}', $2),
		(gen_random_uuid(), $1, 'test.new', '{}', $3)`, f.wsA.ID, old, newer)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.webhook_deliveries(app_id, action_id, status, at) values
		($1, 'a1', 200, $2), ($1, 'a2', 200, $3)`, appID, old, newer)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.audit_log(actor, action, at) values ('x','old', $1), ('x','new', $2)`, old, newer)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.audit_events(actor_kind, actor_id, action, ts) values
		('user', $1, 'old', $2), ('user', $1, 'new', $3)`, f.owner.ID, old, newer)
	must(t, err)

	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: toMap(RetentionConfig{
		EventsDays: 90, WebhookDeliveriesDays: 30, AuditDays: 90,
	})}, f.owner.ID)
	must(t, err)

	if err := f.s.RetentionJob(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.events where type = 'test.old'`).Scan(&n))
	if n != 0 {
		t.Fatalf("old event kept: %d", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.events where type = 'test.new'`).Scan(&n))
	if n != 1 {
		t.Fatalf("new event removed: %d", n)
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.webhook_deliveries where action_id = 'a1'`).Scan(&n))
	if n != 0 {
		t.Fatalf("old delivery kept")
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.webhook_deliveries where action_id = 'a2'`).Scan(&n))
	if n != 1 {
		t.Fatalf("new delivery removed")
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_log where action = 'old'`).Scan(&n))
	if n != 0 {
		t.Fatalf("old audit_log kept")
	}
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where action = 'old'`).Scan(&n))
	if n != 0 {
		t.Fatalf("old audit_events kept")
	}
}

func TestRetentionSettingsRoundTrip(t *testing.T) {
	f := setup(t)
	v, err := f.s.GetRetentionSetting(ctx)
	must(t, err)
	if v.Source != "env" {
		t.Fatalf("source %s", v.Source)
	}
	saved, err := f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{
		"events_days": 120, "webhook_deliveries_days": 45, "audit_days": 400,
	}}, f.owner.ID)
	must(t, err)
	if saved.Source != "settings" {
		t.Fatalf("saved source %s", saved.Source)
	}
	cfg := retentionFromMap(saved.Config)
	if cfg.EventsDays != 120 || cfg.WebhookDeliveriesDays != 45 || cfg.AuditDays != 400 {
		t.Fatalf("config %+v", cfg)
	}
}

func TestRetentionPartialPut(t *testing.T) {
	f := setup(t)
	_, err := f.s.SaveRetentionSetting(ctx, SettingInput{Config: toMap(RetentionConfig{
		EventsDays: 100, WebhookDeliveriesDays: 40, AuditDays: 200,
	})}, f.owner.ID)
	must(t, err)
	saved, err := f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"events_days": 110}}, f.owner.ID)
	must(t, err)
	cfg := retentionFromMap(saved.Config)
	if cfg.EventsDays != 110 || cfg.WebhookDeliveriesDays != 40 || cfg.AuditDays != 200 {
		t.Fatalf("merge failed: %+v", cfg)
	}
}

func TestRetentionValidation(t *testing.T) {
	f := setup(t)
	_, err := f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"events_days": "ninety"}}, f.owner.ID)
	if status(err) != 400 {
		t.Fatalf("string events_days: %v", err)
	}
	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"audit_days": 29}}, f.owner.ID)
	if status(err) != 400 {
		t.Fatalf("audit_days below min: %v", err)
	}
	_, err = f.s.SaveRetentionSetting(ctx, SettingInput{Config: map[string]any{"events_days": 4000}}, f.owner.ID)
	if status(err) != 400 {
		t.Fatalf("events_days above max: %v", err)
	}
}

func TestResealRotatesBlob(t *testing.T) {
	f := setup(t)
	a, b := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	f.s.Cfg.Secret = a
	plain := []byte(`{"s3.secret_access_key":"sekret"}`)
	enc, err := auth.NewKeyRing(a, "").Seal(plain)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.instance_settings(key, config, secrets_enc) values ('storage', '{}', $1)
		on conflict (key) do update set secrets_enc = excluded.secrets_enc`, enc)
	must(t, err)
	f.s.Cfg.Secret = b
	f.s.Cfg.PreviousSecret = a
	got, err := f.s.Ring().Open(enc)
	must(t, err)
	if string(got) != string(plain) {
		t.Fatalf("open under rotation: %q", got)
	}
	rep, err := f.s.Reseal(ctx)
	must(t, err)
	if rep.InstanceSettings != 1 {
		t.Fatalf("reseal count %d", rep.InstanceSettings)
	}
	var next []byte
	must(t, f.s.DB.QueryRow(ctx, `select secrets_enc from flutics.instance_settings where key = 'storage'`).Scan(&next))
	f.s.Cfg.PreviousSecret = ""
	got, err = f.s.Ring().Open(next)
	must(t, err)
	if string(got) != string(plain) {
		t.Fatal("decrypt after reseal without previous")
	}
	if next[0] != 0x01 {
		t.Fatal("expected prefixed blob after reseal")
	}

	dirPlain := []byte(`{"client_email":"svc@test","private_key":"x"}`)
	dirEnc, err := f.s.Ring().Seal(dirPlain)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `insert into flutics.directory_syncs(workspace_id, provider, admin_email, credentials_enc, enabled, sync_every_seconds)
		values ($1, 'google', 'admin@test', $2, false, 1800) on conflict (workspace_id) do update set credentials_enc = excluded.credentials_enc`, f.wsA.ID, dirEnc)
	must(t, err)
	rep, err = f.s.Reseal(ctx)
	must(t, err)
	if rep.DirectorySyncs != 1 {
		t.Fatalf("directory reseal count %d", rep.DirectorySyncs)
	}
	var dirNext []byte
	must(t, f.s.DB.QueryRow(ctx, `select credentials_enc from flutics.directory_syncs where workspace_id = $1`, f.wsA.ID).Scan(&dirNext))
	gotDir, err := f.s.Ring().Open(dirNext)
	must(t, err)
	if string(gotDir) != string(dirPlain) {
		t.Fatal("directory credentials after reseal")
	}
}

func TestSCIMTokenExpiry(t *testing.T) {
	f := setup(t)
	if _, err := f.s.CreateSCIMToken(ctx, f.wsA.ID, f.owner.ID, -1); status(err) != 400 {
		t.Fatalf("negative expiry: %v", err)
	}
	if _, err := f.s.CreateSCIMToken(ctx, f.wsA.ID, f.owner.ID, 4000); status(err) != 400 {
		t.Fatalf("overflow expiry: %v", err)
	}
	raw, err := f.s.CreateSCIMToken(ctx, f.wsA.ID, f.owner.ID, 1)
	must(t, err)
	_, err = f.s.SCIMWorkspace(ctx, raw)
	must(t, err)
	_, err = f.s.DB.Exec(ctx, `update flutics.scim_tokens set expires_at = now() - interval '1 hour' where token_hash = $1`, auth.HashToken(raw))
	must(t, err)
	if _, err := f.s.SCIMWorkspace(ctx, raw); err == nil {
		t.Fatal("expired token should fail")
	}
}
