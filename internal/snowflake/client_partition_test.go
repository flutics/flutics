package snowflake_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

func TestClientSyncThreePartitions(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "SF_SYNC_PART", MaxRows: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 3 {
		t.Fatalf("rows=%d", len(out.Rows))
	}
}

func TestClientAsyncThreePartitions(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "SF_ASYNC_PART", MaxRows: 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 3 {
		t.Fatalf("rows=%d", len(out.Rows))
	}
}

func TestClientPartitionTruncatedMidPartition(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "SF_SYNC_PART", MaxRows: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) != 2 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
}

func TestClientPartitionByteCapTruncates(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "SF_SYNC_PART", MaxRows: 0, MaxBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) < 1 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
}

func TestReadResponseBodyLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/statements" {
			http.NotFound(w, r)
			return
		}
		w.Write(make([]byte, 80000))
	}))
	t.Cleanup(srv.Close)
	c := &snowflake.Client{HTTP: srv.Client(), BaseURL: func(string) string { return srv.URL }, MaxResponseBytes: 1024}
	_, err := c.Execute(context.Background(), "a", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{SQL: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
}
