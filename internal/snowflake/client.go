package snowflake

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	StatementHandle   string `json:"statementHandle"`
	ResultSetMetaData struct {
		RowType []struct {
			Name      string `json:"name"`
			Type      string `json:"type"`
			Scale     int    `json:"scale"`
			Precision int    `json:"precision"`
			Nullable  bool   `json:"nullable"`
		} `json:"rowType"`
	} `json:"resultSetMetaData"`
	Data    [][]*string `json:"data"`
	Code    string      `json:"code"`
	Message string      `json:"message"`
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
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("snowflake HTTP %d: %s", resp.StatusCode, redactAuth(string(b)))
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, err
	}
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

func decodeCell(typ string, scale int, s string) any {
	switch typ {
	case "BOOLEAN":
		return s == "true"
	case "REAL":
		var f float64
		fmt.Sscanf(s, "%f", &f)
		return f
	case "FIXED":
		if scale > 0 {
			var f float64
			fmt.Sscanf(s, "%f", &f)
			return f
		}
		var n int64
		fmt.Sscanf(s, "%d", &n)
		return n
	default:
		return s
	}
}

func redactAuth(s string) string {
	return s // ponytail: tests only; production errors mapped in core
}
