package manifest

import "testing"

func TestDeniedSQLTextFunctions(t *testing.T) {
	allowed := map[string]bool{"items": true}
	for _, fn := range []string{"ts_stat", "ts_rewrite", "crosstab", "connectby", "xpath_table"} {
		sql := "select 1 from items where " + fn + "('select 1')"
		if err := CheckSelect(sql, allowed); err == nil {
			t.Fatalf("CheckSelect should reject %s", fn)
		}
		if err := CheckExpr(fn+"('select 1')", "items", allowed); err == nil {
			t.Fatalf("CheckExpr should reject %s", fn)
		}
	}
	raw := "select ts_rank(to_tsvector('en', body), plainto_tsquery('en', :q)) as r from items where to_tsvector('en', body) @@ plainto_tsquery('en', :q)"
	rw, err := RewritePlaceholders(raw, func(string) string { return "text" })
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckSelect(rw.SQL, allowed); err != nil {
		t.Fatalf("legitimate full-text query: %v", err)
	}
}
