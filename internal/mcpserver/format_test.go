package mcpserver

import (
	"strings"
	"testing"
)

func TestAddFormattedRendersDeclaredFormats(t *testing.T) {
	out := map[string]any{
		"rows": []any{map[string]any{"state": "SP", "revenue": float64(123456), "units": float64(3), "margin": 0.255}},
		"metric": map[string]any{"lineage": map[string]any{"metrics": []any{
			map[string]any{"name": "revenue", "format": map[string]any{"type": "currency", "currency": "BRL"}},
			map[string]any{"name": "units"},
			map[string]any{"name": "margin", "format": map[string]any{"type": "percent"}},
		}}},
	}
	addFormatted(out)
	f := out["formatted"].([]map[string]string)
	if len(f) != 1 || f[0]["revenue"] != "BRL 1,234.56" || f[0]["margin"] != "25.5%" {
		t.Fatalf("formatted = %v", f)
	}
	if _, ok := f[0]["units"]; ok {
		t.Fatalf("a metric without a format must not be listed: %v", f)
	}
	plain := map[string]any{"rows": []any{map[string]any{"n": 1.0}}, "metric": map[string]any{"lineage": map[string]any{"metrics": []any{map[string]any{"name": "n"}}}}}
	addFormatted(plain)
	if _, ok := plain["formatted"]; ok {
		t.Fatal("no formats declared, nothing should be added")
	}
}

func TestAddPricing(t *testing.T) {
	out := map[string]any{"rows": []any{
		map[string]any{"product": "a", "revenue": 10000.0, "cost": "7000"},
		map[string]any{"product": "b", "revenue": 0.0, "cost": 5.0},
		map[string]any{"product": "c", "revenue": nil, "cost": 5.0},
		map[string]any{"product": "d", "revenue": 10000.0, "cost": 0.0},
	}}
	p := &pricingIn{Revenue: "revenue", Cost: "cost", TargetMargin: 0.3}
	if err := addPricing(out, p, []string{"revenue", "cost"}); err != nil {
		t.Fatal(err)
	}
	r := out["pricing"].([]map[string]any)
	if len(r) != 4 || r[0]["margin_pct"] != 0.3 || r[0]["required_revenue"] != 10000.0 || r[0]["price_change_pct"] != 0.0 {
		t.Fatalf("row 0 = %v", r[0])
	}
	if r[1]["margin_pct"] != nil || r[2]["price_change_pct"] != nil || r[3]["price_change_pct"] != nil {
		t.Fatalf("zero or null revenue must give nulls: %v %v", r[1], r[2])
	}
	if out["pricing_note"] == nil {
		t.Fatal("missing note about elasticity")
	}
	if err := addPricing(out, p, []string{"revenue"}); err == nil {
		t.Fatal("cost not queried must fail")
	}
	if err := addPricing(out, &pricingIn{Revenue: "revenue", Cost: "cost", TargetMargin: 1}, []string{"revenue", "cost"}); err == nil {
		t.Fatal("target 1 must fail")
	}
	none := map[string]any{}
	if err := addPricing(none, nil, nil); err != nil || none["pricing"] != nil {
		t.Fatal("no pricing input must add nothing")
	}
}

func TestInstructionsSteerToMetrics(t *testing.T) {
	for _, want := range []string{"query_metrics", "op=list", "op=explain", "lineage warnings", "never calculate money"} {
		if !strings.Contains(instructions, want) {
			t.Errorf("instructions missing %q", want)
		}
	}
}
