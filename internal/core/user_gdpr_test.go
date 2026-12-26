package core

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestUserExportAndAnonymize(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	_, err = f.s.RunAction(ctx, res.App.ID, "create_note", map[string]any{"body": "gdpr note"}, alice, nil)
	must(t, err)

	var buf bytes.Buffer
	sum, err := f.s.ExportUserData(ctx, f.alice.ID, &buf)
	must(t, err)
	if sum.AppRows < 1 || sum.AppTables < 1 {
		t.Fatalf("export app data: %+v", sum)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	must(t, err)
	var foundNote bool
	for _, f := range zr.File {
		if !strings.Contains(f.Name, "notes.json") {
			continue
		}
		rc, err := f.Open()
		must(t, err)
		var rows []map[string]any
		must(t, json.NewDecoder(rc).Decode(&rows))
		rc.Close()
		for _, row := range rows {
			if row["body"] == "gdpr note" {
				foundNote = true
			}
		}
	}
	if !foundNote {
		t.Fatal("export missing note row")
	}

	uBefore, err := f.s.GetUser(ctx, f.alice.ID)
	must(t, err)
	email := uBefore.Email
	f.s.Audit(ctx, f.wsA.ID, f.alice.ID, "", "auth.login", email, nil)

	report, err := f.s.AnonymizeUser(ctx, f.alice.ID)
	must(t, err)
	if len(report.AppReferences) < 1 {
		t.Fatalf("expected app references: %+v", report)
	}
	uAfter, err := f.s.GetUser(ctx, f.alice.ID)
	must(t, err)
	if uAfter.Email == email || !strings.HasSuffix(uAfter.Email, "@"+anonymizedEmailDomain) {
		t.Fatalf("email not anonymized: %q", uAfter.Email)
	}
	if uAfter.Name != "Deleted user" || uAfter.Status != "suspended" {
		t.Fatalf("user row: %+v", uAfter)
	}

	var emailHits int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.users where lower(email) = lower($1)`, email).Scan(&emailHits))
	if emailHits != 0 {
		t.Fatalf("email still in users: %d", emailHits)
	}
	var auditEmail int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from flutics.audit_events where coalesce(details,'{}'::jsonb)::text ilike $1 or lower(target_id) = lower($1)`, "%"+email+"%").Scan(&auditEmail))
	if auditEmail != 0 {
		t.Fatalf("email still in audit_events: %d", auditEmail)
	}
}
