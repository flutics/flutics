package snowflake_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
)

func TestClientStatementRetrySameRequestID(t *testing.T) {
	var posts atomic.Int32
	var firstID, retryID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/statements" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		id := r.URL.Query().Get("requestId")
		retry := r.URL.Query().Get("retry")
		n := posts.Add(1)
		if n == 1 {
			firstID = id
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(map[string]string{"message": "try again"})
			return
		}
		retryID = id
		if retry != "true" {
			t.Errorf("retry=%q", retry)
		}
		json.NewEncoder(w).Encode(map[string]any{
			"statementHandle": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"resultSetMetaData": map[string]any{
				"rowType": []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
			},
			"data": [][]*string{{strPtr("1")}},
		})
	}))
	t.Cleanup(srv.Close)
	c := &snowflake.Client{HTTP: srv.Client(), BaseURL: func(string) string { return srv.URL }}
	out, err := c.Execute(context.Background(), "a", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "select 1"})
	if err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 2 {
		t.Fatalf("posts=%d", posts.Load())
	}
	if firstID == "" || firstID != retryID {
		t.Fatalf("requestId first=%q retry=%q", firstID, retryID)
	}
	if len(out.Rows) != 1 {
		t.Fatalf("rows=%d", len(out.Rows))
	}
}

func strPtr(s string) *string { return &s }
