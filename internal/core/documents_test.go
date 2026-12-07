package core

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/pdfdoc"
)

const docsApp = `
manifest: 1
name: Docs
slug: docs
tables:
  notes:
    columns:
      body: { type: text, required: true, max_length: 500 }
      owner_id: { type: user, default: $user_id }
    rls:
      select: "owner_id = current_user_id()"
      insert: "owner_id = current_user_id()"
queries:
  - id: mine
    sql: select body from notes order by created_at
    rate_limit: 1000/min
  - id: many
    sql: select g as body from generate_series(1, 2001) g
    rate_limit: 1000/min
actions:
  - id: create_note
    kind: insert_data
    table: notes
    args: { body: {} }
    rate_limit: 1000/min
`

const noteTmpl = `<h1>{{brand.name}}</h1><table><tr><th>Note</th></tr><tr data-each><td>{{body}}</td></tr></table><p>{{missing}}end</p>`

func renderPDF(t *testing.T, f *fixture, app, doc string, id *Identity) (string, error) {
	t.Helper()
	u, _, _, err := f.s.RenderDocument(ctx, app, doc, nil, id)
	if err != nil {
		return "", err
	}
	pu, err := url.Parse(u)
	must(t, err)
	exp, _ := strconv.ParseInt(pu.Query().Get("exp"), 10, 64)
	data, ct, _, err := f.s.OpenSignedDelivery(ctx, strings.TrimPrefix(pu.Path, "/api/v1/rt/deliveries/"), exp, "attachment", pu.Query().Get("sig"))
	must(t, err)
	if ct != "application/pdf" || !strings.HasPrefix(string(data), "%PDF-") {
		t.Fatalf("not a pdf: %q", ct)
	}
	return string(data), nil
}

func TestDocumentRendersUnderCallerRLS(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, docsApp)
	must(t, err)
	app := res.App.ID
	alice, bob := f.ident(t, f.alice, f.wsA), f.ident(t, f.bob, f.wsA)
	for _, n := range []struct {
		id   *Identity
		body string
	}{{alice, "alice-secret"}, {bob, `bob <img src=x> {{brand.name}} (x)`}} {
		_, err := f.s.RunAction(ctx, app, "create_note", map[string]any{"body": n.body}, n.id, nil)
		must(t, err)
	}
	must(t, f.s.SetDocument(ctx, app, "notes_pdf", noteTmpl, "mine", ""))

	a, err := renderPDF(t, f, app, "notes_pdf", alice)
	must(t, err)
	if !strings.Contains(a, "alice-secret") || strings.Contains(a, "bob") {
		t.Fatal("alice's PDF must contain only her rows")
	}
	b, err := renderPDF(t, f, app, "notes_pdf", bob)
	must(t, err)
	if strings.Contains(b, "alice-secret") {
		t.Fatal("bob's PDF leaked alice's row")
	}
	// Values stay literal text: no markup, no placeholder expansion, parens escaped.
	if !strings.Contains(b, `<img`) || !strings.Contains(b, `{{brand.name}}`) || !strings.Contains(b, `\(x\)`) {
		t.Fatal("bob's value was not rendered literally")
	}
	// A missing field renders empty, never the placeholder.
	if strings.Contains(a, "missing") {
		t.Fatal("missing placeholder leaked")
	}
}

func TestDocumentValidationAndCaps(t *testing.T) {
	f := setup(t)
	res, err := f.publish(t, f.wsA, f.owner, docsApp)
	must(t, err)
	app := res.App.ID
	alice := f.ident(t, f.alice, f.wsA)

	for name, call := range map[string]func() error{
		"bad id":        func() error { return f.s.SetDocument(ctx, app, "Bad-ID", "<p>x</p>", "mine", "") },
		"unknown query": func() error { return f.s.SetDocument(ctx, app, "ok", "<p>x</p>", "nope", "") },
		"empty":         func() error { return f.s.SetDocument(ctx, app, "ok", "  ", "mine", "") },
		"too big": func() error {
			return f.s.SetDocument(ctx, app, "ok", strings.Repeat("a", pdfdoc.MaxTemplateBytes+1), "mine", "")
		},
	} {
		if err := call(); status(err) != 400 {
			t.Fatalf("%s: want 400, got %v", name, err)
		}
	}
	if _, err := renderPDF(t, f, app, "absent", alice); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown document: %v", err)
	}
	if _, _, _, err := f.s.RenderDocument(ctx, app, "absent", nil, nil); status(err) != 401 {
		t.Fatalf("no identity: %v", err)
	}
	must(t, f.s.SetDocument(ctx, app, "many", `<table><tr data-each><td>{{body}}</td></tr></table>`, "many", "../evil.pdf"))
	if _, err := renderPDF(t, f, app, "many", alice); status(err) != 413 {
		t.Fatalf("row cap: want 413, got %v", err)
	}
	var fn string
	must(t, f.s.DB.QueryRow(ctx, `select filename from flutics.app_documents where app_id=$1 and id='many'`, app).Scan(&fn))
	if strings.Contains(fn, "/") {
		t.Fatalf("filename not sanitized: %q", fn)
	}
}
