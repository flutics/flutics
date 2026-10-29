package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/events"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func TestWebhookOutboxNoPlaintextSecrets(t *testing.T) {
	f := setup(t)
	rt := &appRuntime{WorkspaceID: f.wsA.ID, Slug: "app"}
	a := &manifest.Action{AfterCommit: []*manifest.AfterCommitStep{{Webhook: &manifest.WebhookRequest{
		URL: "https://example.com/{{secret:hook}}", Headers: map[string]string{"Authorization": "Bearer {{secret:hook}}"},
	}}}}
	vals := webhookVals(rt, a.ID, &Identity{UserID: f.owner.ID, Email: f.owner.Email}, nil, nil)
	target, body, headers, _, secretSlots, _, err := renderWebhookRequest(a.AfterCommit[0].Webhook, vals)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(target, "super-secret-token") || strings.Contains(string(body), "super-secret-token") {
		t.Fatal("secret substituted at enqueue time")
	}
	ev := events.Event{
		WorkspaceID: rt.WorkspaceID,
		Type:        "test.after_commit",
		Delivery: &events.EventDelivery{Webhook: &events.EventWebhook{
			URL: target, Headers: headers, Body: body, SecretSlots: secretSlots,
		}},
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), "super-secret-token") {
		t.Fatal("plaintext secret in outbox JSON")
	}
	if strings.Contains(string(raw), "{{secret:hook}}") {
		t.Fatal("manifest secret placeholder must be replaced with marker at enqueue")
	}
	if len(secretSlots) != 2 {
		t.Fatalf("secret slots=%v", secretSlots)
	}
}
