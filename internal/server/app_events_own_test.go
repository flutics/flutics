package server

import (
	"context"
	"testing"
)

func TestAppEventOwnEndpoints(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var shopID string
	must(t, e.svc.DB.QueryRow(ctx, `select id::text from flutics.apps where slug = 'fixture-crm'`).Scan(&shopID))
	tok, _, err := e.svc.Ring().SignAppTokenWithLinkEpoch(e.users["member"].ID, shopID, e.wsA.ID, "", e.svc.SharesEpoch(ctx, e.wsA.ID))
	must(t, err)
	c := e.anon()
	c.bearer, c.origin = tok, ""
	var out map[string]any
	if st := c.do("GET", scopedAppAPI("ws-a", "fixture-crm", "/app-events/own"), nil, &out); st != 200 {
		t.Fatalf("own: %d", st)
	}
	if _, ok := out["subscriptions"]; !ok {
		t.Fatalf("missing subscriptions: %v", out)
	}
	out = nil
	if st := c.do("GET", scopedAppAPI("ws-a", "fixture-crm", "/app-events/own/deliveries"), nil, &out); st != 200 {
		t.Fatalf("deliveries: %d", st)
	}
	if _, ok := out["deliveries"]; !ok {
		t.Fatalf("missing deliveries")
	}
	if _, ok := out["published"]; !ok {
		t.Fatalf("missing published")
	}
	raw, _ := out["deliveries"].([]any)
	for _, row := range raw {
		m, _ := row.(map[string]any)
		if m["data"] != nil {
			t.Fatal("payload leaked")
		}
	}
}
