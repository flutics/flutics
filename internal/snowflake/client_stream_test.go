package snowflake_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadow-platform/meadow/internal/snowflake"
	"github.com/meadow-platform/meadow/internal/snowflake/sftest"
)

const streamReviewHandle = "44444444-4444-4444-8444-444444444444"

func streamReviewMeta(colType string, parts int) string {
	p := make([]string, parts)
	for i := range p {
		p[i] = `{"rowCount":1}`
	}
	return fmt.Sprintf(`{"rowType":[{"name":"N","type":"%s","scale":0,"precision":38,"nullable":false}],"partitionInfo":[%s]}`, colType, strings.Join(p, ","))
}

func streamReviewRows(vals ...string) string {
	var r []string
	for _, v := range vals {
		r = append(r, fmt.Sprintf(`["%s"]`, v))
	}
	return "[" + strings.Join(r, ",") + "]"
}

func streamReviewBody(meta, data, handle string) string {
	return fmt.Sprintf(`{"resultSetMetaData":%s,"data":%s,"code":"090001","statementStatusUrl":"/api/v2/statements/%s","requestId":"r","sqlState":"00000","statementHandle":%q,"message":"ok","createdOn":1}`, meta, data, handle, handle)
}

func streamReviewClient(t *testing.T, body string) *snowflake.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &snowflake.Client{
		HTTP:             srv.Client(),
		BaseURL:          func(string) string { return srv.URL },
		MaxResponseBytes: snowflake.DefaultMaxResponseBytes,
	}
}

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

func TestClientStream10MBPartitionMaxRows10(t *testing.T) {
	big := make([]string, 0, 10000)
	for i := 0; i < 10000; i++ {
		big = append(big, strings.Repeat("x", 1000))
	}
	body := streamReviewBody(streamReviewMeta("TEXT", 1), streamReviewRows(big...), streamReviewHandle)
	c := streamReviewClient(t, body)
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "select 1", MaxRows: 10, MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) != 10 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
	if out.QueryID != streamReviewHandle {
		t.Fatalf("handle=%q", out.QueryID)
	}
}

func TestClientStream10MBPartitionMaxBytes1MB(t *testing.T) {
	big := make([]string, 0, 10000)
	for i := 0; i < 10000; i++ {
		big = append(big, strings.Repeat("x", 1000))
	}
	body := streamReviewBody(streamReviewMeta("TEXT", 1), streamReviewRows(big...), streamReviewHandle)
	c := streamReviewClient(t, body)
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "select 1", MaxRows: 100000, MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) < 1 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
}

func TestClientStreamDataFirstMaxRows2FiveRows(t *testing.T) {
	data := streamReviewRows("1", "2", "3", "4", "5")
	meta := streamReviewMeta("FIXED", 1)
	body := fmt.Sprintf(`{"data":%s,"resultSetMetaData":%s,"code":"090001","statementHandle":%q,"message":"ok"}`, data, meta, streamReviewHandle)
	c := streamReviewClient(t, body)
	out, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "select 1", MaxRows: 2, MaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Truncated || len(out.Rows) != 2 {
		t.Fatalf("trunc=%v rows=%d", out.Truncated, len(out.Rows))
	}
	if out.Rows[0][0] != int64(1) || out.Rows[1][0] != int64(2) {
		t.Fatalf("rows=%v", out.Rows)
	}
}

func TestClientStreamMalformedJSONDecodeError(t *testing.T) {
	c := streamReviewClient(t, `{"resultSetMetaData":`)
	_, err := c.Execute(context.Background(), "acct", snowflake.StaticTokenAuth{Token: "t", Type: "OAUTH"}, snowflake.Statement{
		SQL: "select 1", MaxRows: 10, MaxBytes: 1 << 20,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, snowflake.ErrResponseDecode) {
		t.Fatalf("got %v", err)
	}
}
