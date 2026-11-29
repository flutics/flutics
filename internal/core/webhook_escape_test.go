package core

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flutics/flutics/internal/manifest"
)

// Argument values must stay inside their JSON string: no extra fields, no broken body.
func TestWebhookBodyEscapesValues(t *testing.T) {
	req := &manifest.WebhookRequest{
		URL: "https://example.com/x",
		Body: map[string]any{
			"to":   "{{args.to}}",
			"text": "{{user.name}}: {{args.text}}",
			"list": []any{map[string]any{"v": "{{args.text}}"}},
		},
	}
	for _, text := range []string{
		`say "hi"`,
		"line\r\nbreak\ttab\x00",
		`x","to":"15550000000`,
		`back\slash\`,
		`<a&b> é 漢 ` + " ",
		"{{secret:k}} {{args.to}}",
		"",
	} {
		_, body, _, _, _, _, err := renderWebhookRequest(req, map[string]string{
			"args.to": "1", "args.text": text, "user.name": `A "B"`,
		})
		must(t, err)
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("%q: invalid JSON %s: %v", text, body, err)
		}
		want := map[string]any{"to": "1", "text": `A "B": ` + text, "list": []any{map[string]any{"v": text}}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %#v", text, got)
		}
	}
}
