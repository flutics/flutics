package mcpserver

import "testing"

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
