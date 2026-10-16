package core

import "testing"

func TestRefuseZeroRowsForbiddenVsNotFound(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, notesApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)

	r, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": "hello"}, alice, nil)
	must(t, err)
	noteID := r.Rows[0]["id"].(string)

	_, err = f.s.RunAction(ctx, app, "update_note", map[string]any{"id": noteID, "body": "nope"}, bob, nil)
	if status(err) != 403 {
		t.Fatalf("existing row blocked by RLS: want 403, got %v", err)
	}
	e, ok := AsError(err)
	if !ok || e.Code != "forbidden" {
		t.Fatalf("want forbidden code, got %v", err)
	}

	missing := newUUID()
	_, err = f.s.RunAction(ctx, app, "update_note", map[string]any{"id": missing, "body": "x"}, alice, nil)
	if status(err) != 404 {
		t.Fatalf("missing row: want 404, got %v", err)
	}
	e, ok = AsError(err)
	if !ok || e.Code != "not_found" {
		t.Fatalf("want not_found code, got %v", err)
	}
}

func TestAPIErrorBodyShape(t *testing.T) {
	b := APIErrorBody(codedErr(403, "forbidden", "not permitted by row-level security on notes"))
	errObj, ok := b["error"].(map[string]any)
	if !ok {
		t.Fatalf("error object: %v", b)
	}
	if errObj["code"] != "forbidden" || errObj["message"] == "" {
		t.Fatalf("unexpected body: %v", b)
	}
}
