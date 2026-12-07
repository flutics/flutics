package pdfdoc

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
)

func render(t *testing.T, tmpl string, sc map[string]string, rows []map[string]string, o Options) []byte {
	t.Helper()
	f, err := Fill(tmpl, sc, rows)
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := Render(f, o)
	if err != nil {
		t.Fatal(err)
	}
	return pdf
}

func TestFillEscapesEveryValue(t *testing.T) {
	evil := `<img src=x onerror=1></td><td>{{secret}}"&`
	out, err := Fill(`<p>{{name}}</p><table><tr data-each><td>{{name}}</td></tr></table>`,
		map[string]string{"secret": "S3CRET"}, []map[string]string{{"name": evil}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "<img") || strings.Contains(out, "S3CRET") || strings.Count(out, "<td>") != 1 {
		t.Fatalf("value was interpreted as markup or placeholder: %s", out)
	}
	// Rendered text keeps the literal characters, so nothing was dropped.
	pdf := render(t, `<p>{{name}}</p>`, nil, []map[string]string{{"name": "<b>x</b> (a)"}}, Options{})
	if !strings.Contains(string(pdf), `\(a\)`) || !strings.Contains(string(pdf), "<b>x</b>") {
		t.Fatal("literal text missing or parentheses not escaped in PDF")
	}
}

func TestFillMissingFieldsRenderEmpty(t *testing.T) {
	out, _ := Fill(`<p>a{{nope}}b</p><table><tr data-each><td>{{x}}|{{nope}}</td></tr></table>`, nil,
		[]map[string]string{{"x": "1"}, {}})
	if strings.Contains(out, "{{") || !strings.Contains(out, "a</p>") && !strings.Contains(out, "ab") {
		t.Fatalf("placeholder leaked: %s", out)
	}
	if strings.Count(out, "<td>") != 2 || !strings.Contains(out, "1|") {
		t.Fatalf("rows not repeated: %s", out)
	}
	// No rows at all still renders (empty data region).
	if _, err := Render(mustFill(t, `<p>{{x}}</p>`, nil, nil), Options{}); err != nil {
		t.Fatal(err)
	}
}

func mustFill(t *testing.T, tm string, sc map[string]string, rows []map[string]string) string {
	t.Helper()
	s, err := Fill(tm, sc, rows)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSizeCaps(t *testing.T) {
	if _, err := Fill(strings.Repeat("a", MaxTemplateBytes+1), nil, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("template cap: %v", err)
	}
	if _, err := Fill("<p/>", nil, make([]map[string]string, MaxRows+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("row cap: %v", err)
	}
	rows := make([]map[string]string, MaxRows)
	for i := range rows {
		rows[i] = map[string]string{"v": strings.Repeat("word ", 100)}
	}
	f, err := Fill(`<table><tr data-each><td>{{v}}</td></tr></table>`, nil, rows)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(f, Options{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("page cap: %v", err)
	}
}

func TestBrandingAndLongWords(t *testing.T) {
	logo := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	logo.Set(0, 0, color.NRGBA{200, 0, 0, 255})
	pdf := render(t, `<img data-logo><h1>{{brand.name}}</h1><p>`+strings.Repeat("x", 400)+`</p>`,
		map[string]string{"brand.name": "Acme Ltda"}, nil, Options{Logo: logo, Accent: "#0a7"})
	s := string(pdf)
	for _, want := range []string{"%PDF-1.4", "/Im1 Do", "Acme", "%%EOF", "0.000 0.667 0.467 rg"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q", want)
		}
	}
	// Invalid accent must not reach the content stream.
	if p := render(t, `<h1>t</h1>`, nil, nil, Options{Accent: "red) Tj"}); strings.Contains(string(p), "red") {
		t.Fatal("accent injected")
	}
}

// Every xref entry must point at its object, or viewers reject the file.
func TestXrefOffsetsValid(t *testing.T) {
	pdf := string(render(t, `<h1>t</h1><table><tr><th>a</th></tr><tr data-each><td>{{v}}</td></tr></table>`, nil,
		[]map[string]string{{"v": "1"}}, Options{Logo: image.NewNRGBA(image.Rect(0, 0, 2, 2))}))
	x := strings.LastIndex(pdf, "\nxref\n") + 1
	lines := strings.Split(pdf[x:], "\n")[3:] // skip "xref", "0 N", free entry
	n := 0
	for _, l := range lines {
		if !strings.HasSuffix(l, " 00000 n ") {
			break
		}
		n++
		var off int
		if _, err := fmt.Sscanf(l, "%d", &off); err != nil || !strings.HasPrefix(pdf[off:], fmt.Sprintf("%d 0 obj", n)) {
			t.Fatalf("bad offset for object %d: %q", n, l)
		}
	}
	if n < 7 {
		t.Fatalf("only %d objects", n)
	}
}

func TestHostileStructure(t *testing.T) {
	deep := strings.Repeat("<div>", 5000) + "x"
	if _, err := Render(deep, Options{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("deep nesting: %v", err)
	}
	wide := "<table><tr>" + strings.Repeat("<td>a</td>", maxCells+1) + "</tr></table>"
	if _, err := Render(wide, Options{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("wide row: %v", err)
	}
	if p, err := Render("", Options{}); err != nil || !strings.Contains(string(p), "/Count 1") {
		t.Fatalf("empty document: %v", err)
	}
}
