package snowflake_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

func TestClientStreamTruncatesMaxRowsRealKeyOrder(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_STREAM_TRUNC_ROWS", MaxRows: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) != 1 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
	if out.QueryID != sftest.HandleStream {
		t.Fatalf("handle=%q", out.QueryID)
	}
	if out.Rows[0][0] != int64(1) {
		t.Fatalf("row=%v", out.Rows[0])
	}
}

func TestClientStreamTruncatesMaxBytesRealKeyOrder(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_STREAM_TRUNC_BYTES", MaxBytes: 500,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) != 1 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
	if out.QueryID != sftest.HandleStream {
		t.Fatalf("handle=%q", out.QueryID)
	}
}

func TestClientStreamDataBeforeMetadata(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_STREAM_DATA_FIRST", MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 1 {
		t.Fatalf("rows=%d", len(out.Rows))
	}
	if out.Rows[0][0] != int64(1) {
		t.Fatalf("typed=%v", out.Rows[0][0])
	}
}

func TestClientStreamOversizedTailFieldRejected(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	const lim = 512 << 10
	c := &snowflake.Client{
		HTTP:             mock.HTTP.Client(),
		BaseURL:          func(string) string { return mock.HTTP.URL },
		MaxResponseBytes: lim,
	}
	_, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_STREAM_HUGE_TAIL", MaxRows: 1,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, snowflake.ErrResponseTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestClientHugePartitionTruncatesWithByteCap(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	const cap = 1 << 20
	c := &snowflake.Client{
		HTTP:             mock.HTTP.Client(),
		BaseURL:          func(string) string { return mock.HTTP.URL },
		MaxResponseBytes: cap,
	}
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_HUGE_PART", MaxBytes: cap,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated {
		t.Fatal("expected truncated")
	}
	if len(out.Rows) < 1 {
		t.Fatalf("rows=%d", len(out.Rows))
	}
	if s, ok := out.Rows[0][0].(string); !ok || s != "small" {
		t.Fatalf("first row=%v", out.Rows[0])
	}
}

func TestClientHugePartitionFirstRowTooLarge413(t *testing.T) {
	mock := sftest.New()
	t.Cleanup(mock.Close)
	huge := strings.Repeat("y", 64<<10)
	mock.SetHugePartition0(huge)
	t.Cleanup(mock.ClearHugePartition0)
	c := &snowflake.Client{HTTP: mock.HTTP.Client(), BaseURL: func(string) string { return mock.HTTP.URL }}
	_, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "SF_HUGE_PART0", MaxBytes: 1024,
	})
	if err == nil {
		t.Fatal("expected error")
	}
}
