package core

import (
	"context"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/manifest"
)

func TestAuditActionMutationColumnsOnly(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	alice := f.ident(t, f.alice, f.wsA)
	_, err = f.s.RunAction(ctx, pr.App.ID, "create_note", map[string]any{"body": "secret-value"}, alice, nil)
	must(t, err)
	var action, details string
	err = f.s.DB.QueryRow(ctx, `select action, details::text from meadow.audit_events where action = 'action.mutation' order by id desc limit 1`).Scan(&action, &details)
	must(t, err)
	if action != "action.mutation" {
		t.Fatalf("action %q", action)
	}
	if strings.Contains(details, "secret-value") {
		t.Fatalf("details must not contain values: %s", details)
	}
	if !strings.Contains(details, "body") {
		t.Fatalf("expected column name in details: %s", details)
	}
}

func TestAuditUploadCreateAndDelete(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	pr, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	policy, err := manifest.MergeUploadPolicy(nil, &manifest.Arg{
		Type: "file", MimeTypes: []string{"text/plain"}, MaxBytes: 100, MaxFilesPerActor: 5, AllowInternal: true,
	}, "1h")
	must(t, err)
	id := f.ident(t, f.alice, f.wsA)
	uploadID, err := f.s.StageUpload(ctx, pr.App.ID, "x", "f", "a.txt", "text/plain", strings.NewReader("hi"), policy, id)
	must(t, err)
	var n int
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.audit_events where action = 'upload.create' and target_id = $1`, uploadID).Scan(&n))
	if n != 1 {
		t.Fatalf("upload.create audits: %d", n)
	}
	must(t, f.s.DeleteStagedUpload(ctx, pr.App.ID, uploadID, id))
	must(t, f.s.DB.QueryRow(ctx, `select count(*) from meadow.audit_events where action = 'upload.delete' and target_id = $1`, uploadID).Scan(&n))
	if n != 1 {
		t.Fatalf("upload.delete audits: %d", n)
	}
}

func TestAuditMCPToolName(t *testing.T) {
	f := setup(t)
	ctx := WithRequestMeta(context.Background(), RequestMeta{ActorKind: "mcp"})
	f.s.Audit(ctx, f.wsA.ID, f.alice.ID, "", "mcp.tool", "run_query", map[string]any{"tool": "run_query"})
	var kind string
	must(t, f.s.DB.QueryRow(ctx, `select actor_kind from meadow.audit_events where action = 'mcp.tool' order by id desc limit 1`).Scan(&kind))
	if kind != "mcp" {
		t.Fatalf("actor_kind %q", kind)
	}
}
