package snowflake

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Client calls the Snowflake SQL API v2.
type Client struct {
	HTTP    *http.Client
	BaseURL func(account string) string
}

type stmtBody struct {
	Statement  string            `json:"statement"`
	Timeout    int               `json:"timeout,omitempty"`
	Role       string            `json:"role,omitempty"`
	Warehouse  string            `json:"warehouse,omitempty"`
	Database   string            `json:"database,omitempty"`
	Schema     string            `json:"schema,omitempty"`
	Bindings   map[string]bindKV `json:"bindings,omitempty"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

type bindKV struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type stmtResp struct {
	StatementHandle    string `json:"statementHandle"`
	StatementStatusURL string `json:"statementStatusUrl"`
	Message            string `json:"message"`
	Code               string `json:"code"`
	ResultSetMetaData  struct {
		RowType []struct {
			Name      string `json:"name"`
			Type      string `json:"type"`
			Scale     int    `json:"scale"`
			Precision int    `json:"precision"`
			Nullable  bool   `json:"nullable"`
		} `json:"rowType"`
		PartitionInfo []struct {
			RowCount int `json:"rowCount"`
		} `json:"partitionInfo"`
	} `json:"resultSetMetaData"`
	Data [][]*string `json:"data"`
}

func (c *Client) Execute(ctx context.Context, account string, a Auth, st Statement) (*Result, error) {
	base := c.BaseURL(account)
	token, typ, err := a.Header(ctx)
	if err != nil {
		return nil, err
	}
	binds := map[string]bindKV{}
	for i, b := range st.Binds {
		val := ""
		if b.Value != nil {
			val = *b.Value
		}
		binds[fmt.Sprintf("%d", i+1)] = bindKV{Type: b.Type, Value: val}
	}
	body := stmtBody{
		Statement: st.SQL,
		Role:      st.Role, Warehouse: st.Warehouse, Database: st.Database, Schema: st.Schema,
		Bindings:   binds,
		Parameters: map[string]string{"MULTI_STATEMENT_COUNT": "1", "TIMEZONE": "UTC", "QUERY_TAG": st.QueryTag},
	}
	if st.Timeout > 0 {
		body.Timeout = int(st.Timeout.Seconds())
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v2/statements", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", typ)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusAccepted {
		var async stmtResp
		if err := json.Unmarshal(b, &async); err != nil {
			return nil, err
		}
		handle := async.StatementHandle
		if handle == "" && async.StatementStatusURL != "" {
			handle = lastPathSegment(async.StatementStatusURL)
		}
		if handle == "" {
			return nil, fmt.Errorf("snowflake async response missing handle")
		}
		return c.pollStatement(ctx, base, token, typ, handle, st)
	}
	if resp.StatusCode >= 400 {
		return nil, parseHTTPError(resp.StatusCode, b)
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, err
	}
	if sr.Code != "" && sr.Code != "090001" {
		return nil, MapAPIError(resp.StatusCode, sr.Code, sr.Message)
	}
	res, err := c.buildResult(&sr, st)
	if err != nil {
		return nil, err
	}
	return c.fetchRemainingPartitions(ctx, base, token, typ, sr.StatementHandle, &sr, res, st)
}

func (c *Client) fetchRemainingPartitions(ctx context.Context, base, token, typ, handle string, sr *stmtResp, res *Result, st Statement) (*Result, error) {
	parts := len(sr.ResultSetMetaData.PartitionInfo)
	cols := res.Columns
	for p := 1; p < parts; p++ {
		more, err := c.fetchPartitionData(ctx, base, token, typ, handle, p, st, cols)
		if err != nil {
			return nil, err
		}
		res.Rows = append(res.Rows, more...)
		if st.MaxRows > 0 && len(res.Rows) >= st.MaxRows {
			res.Truncated = true
			res.Rows = res.Rows[:st.MaxRows]
			break
		}
	}
	return res, nil
}

func (c *Client) pollStatement(ctx context.Context, base, token, typ, handle string, st Statement) (*Result, error) {
	deadline := time.Now().Add(2 * time.Minute)
	if st.Timeout > 0 {
		deadline = time.Now().Add(st.Timeout + 15*time.Second)
	}
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = c.cancelStatement(context.Background(), base, token, typ, handle)
			return nil, ctx.Err()
		case <-tick.C:
			if time.Now().After(deadline) {
				_ = c.cancelStatement(context.Background(), base, token, typ, handle)
				return nil, MapAPIError(408, "000603", "statement timed out")
			}
			res, done, err := c.fetchPartition(ctx, base, token, typ, handle, 0, st)
			if err != nil {
				return nil, err
			}
			if done {
				return res, nil
			}
		}
	}
}

func (c *Client) fetchPartition(ctx context.Context, base, token, typ, handle string, part int, st Statement) (*Result, bool, error) {
	url := fmt.Sprintf("%s/api/v2/statements/%s?partition=%d", base, handle, part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusAccepted {
		return nil, false, nil
	}
	if resp.StatusCode >= 400 {
		return nil, false, parseHTTPError(resp.StatusCode, b)
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, false, err
	}
	if sr.Code != "" && sr.Code != "090001" && len(sr.Data) == 0 && len(sr.ResultSetMetaData.RowType) == 0 {
		return nil, false, MapAPIError(resp.StatusCode, sr.Code, sr.Message)
	}
	res, err := c.buildResult(&sr, st)
	if err != nil {
		return nil, false, err
	}
	parts := len(sr.ResultSetMetaData.PartitionInfo)
	if parts <= 1 {
		return res, true, nil
	}
	res, err = c.fetchRemainingPartitions(ctx, base, token, typ, handle, &sr, res, st)
	return res, true, err
}

func (c *Client) fetchPartitionData(ctx context.Context, base, token, typ, handle string, part int, st Statement, cols []Column) ([][]any, error) {
	url := fmt.Sprintf("%s/api/v2/statements/%s?partition=%d", base, handle, part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, parseHTTPError(resp.StatusCode, b)
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, err
	}
	var rows [][]any
	for _, row := range sr.Data {
		var out []any
		for i, cell := range row {
			if cell == nil {
				out = append(out, nil)
				continue
			}
			typ := "TEXT"
			scale := 0
			if i < len(cols) {
				typ = cols[i].Type
				scale = cols[i].Scale
			}
			out = append(out, decodeCell(typ, scale, *cell))
		}
		rows = append(rows, out)
	}
	return rows, nil
}

func (c *Client) cancelStatement(ctx context.Context, base, token, typ, handle string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v2/statements/"+handle+"/cancel", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (c *Client) buildResult(sr *stmtResp, st Statement) (*Result, error) {
	res := &Result{QueryID: sr.StatementHandle}
	for _, col := range sr.ResultSetMetaData.RowType {
		res.Columns = append(res.Columns, Column{Name: col.Name, Type: col.Type, Scale: col.Scale, Precision: col.Precision, Nullable: col.Nullable})
	}
	for _, row := range sr.Data {
		var out []any
		for i, cell := range row {
			if cell == nil {
				out = append(out, nil)
				continue
			}
			out = append(out, decodeCell(res.Columns[i].Type, res.Columns[i].Scale, *cell))
		}
		res.Rows = append(res.Rows, out)
		if st.MaxRows > 0 && len(res.Rows) >= st.MaxRows {
			res.Truncated = true
			break
		}
	}
	return res, nil
}

func parseHTTPError(status int, b []byte) error {
	var sr stmtResp
	if json.Unmarshal(b, &sr) == nil && (sr.Code != "" || sr.Message != "") {
		return MapAPIError(status, sr.Code, sr.Message)
	}
	return MapAPIError(status, "", string(b))
}

func lastPathSegment(u string) string {
	u = strings.TrimSuffix(u, "/")
	if i := strings.LastIndex(u, "/"); i >= 0 {
		return u[i+1:]
	}
	return u
}

func decodeCell(typ string, scale int, s string) any {
	switch strings.ToUpper(typ) {
	case "BOOLEAN":
		return s == "true"
	case "REAL":
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
		return s
	case "FIXED":
		if scale > 0 {
			if f, err := strconv.ParseFloat(s, 64); err == nil {
				return f
			}
			return s
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		return s
	default:
		return s
	}
}

// ParsePartition is exported for tests.
func ParsePartition(q string) int {
	p, _ := strconv.Atoi(q)
	return p
}
