package snowflake_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

func TestClientNilBindJSONNull(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	nilVal := (*string)(nil)
	_, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "select 1", Binds: []snowflake.Bind{{Type: "TEXT", Value: nilVal}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(mock.LastPostBody, &wire); err != nil {
		t.Fatal(err)
	}
	binds, _ := wire["bindings"].(map[string]any)
	b1, _ := binds["1"].(map[string]any)
	if b1["value"] != nil {
		t.Fatalf("value=%v", b1["value"])
	}
	if s, ok := b1["value"].(string); ok && s == "" {
		t.Fatal("empty string bind")
	}
	raw := string(mock.LastPostBody)
	if !strings.Contains(raw, `"value":null`) {
		t.Fatalf("body=%s", raw)
	}
}
