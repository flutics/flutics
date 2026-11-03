package snowflake

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Client calls the Snowflake SQL API v2.
type Client struct {
	HTTP             *http.Client
	BaseURL          func(account string) string
	UserAgent        string
	MaxResponseBytes int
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
	Type  string  `json:"type"`
	Value *string `json:"value"`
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

var statementHandleRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (c *Client) readBody(resp *http.Response) ([]byte, error) {
	max := c.MaxResponseBytes
	if max <= 0 {
		max = DefaultMaxResponseBytes
	}
	return ReadResponseBody(resp.Body, max)
}

func (c *Client) setStmtHeaders(req *http.Request, token, typ string) {
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", typ)
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
}

func validateStatementHandle(h string) error {
	h = strings.TrimSpace(h)
	if h == "" || !statementHandleRe.MatchString(h) {
		return fmt.Errorf("invalid statement handle")
	}
	return nil
}

func (c *Client) Execute(ctx context.Context, account string, a Auth, st Statement) (*Result, error) {
	requestID := newStatementRequestID()
	res, err := c.executeOnce(ctx, account, a, st, requestID, false)
	if err == nil {
		return res, nil
	}
	if c.shouldRetryStatement(err) {
		return c.executeOnce(ctx, account, a, st, requestID, true)
	}
	return nil, err
}

func (c *Client) shouldRetryStatement(err error) bool {
	if err == nil {
		return false
	}
	var api *APIError
	if errors.As(err, &api) && api.HTTPStatus >= 500 {
		return true
	}
	return false
}

func newStatementRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (c *Client) executeOnce(ctx context.Context, account string, a Auth, st Statement, requestID string, isRetry bool) (*Result, error) {
	base := c.BaseURL(account)
	token, typ, err := a.Header(ctx)
	if err != nil {
		return nil, err
	}
	binds := map[string]bindKV{}
	for i, b := range st.Binds {
		binds[fmt.Sprintf("%d", i+1)] = bindKV{Type: b.Type, Value: b.Value}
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
	c.setStmtHeaders(req, token, typ)
	req.Header.Set("Content-Type", "application/json")
	if requestID == "" {
		requestID = newStatementRequestID()
	}
	q := req.URL.Query()
	q.Set("requestId", requestID)
	if isRetry {
		q.Set("retry", "true")
	}
	req.URL.RawQuery = q.Encode()
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if !isRetry {
			return c.executeOnce(ctx, account, a, st, requestID, true)
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		b, err := c.readBody(resp)
		if err != nil {
			return nil, err
		}
		var async stmtResp
		if err := json.Unmarshal(b, &async); err != nil {
			return nil, err
		}
		handle := async.StatementHandle
		if handle == "" && async.StatementStatusURL != "" {
			handle = lastPathSegment(async.StatementStatusURL)
		}
		if err := validateStatementHandle(handle); err != nil {
			return nil, err
		}
		return c.pollStatement(ctx, base, token, typ, handle, st, requestID)
	}
	if resp.StatusCode >= 400 {
		b, err := c.readBody(resp)
		if err != nil {
			return nil, err
		}
		return nil, parseHTTPError(resp.StatusCode, b)
	}
	if c.shouldStreamStatement(st) {
		res := &Result{}
		meta, _, err := c.streamStatementResponse(resp.Body, st, res, 0)
		if err != nil {
			return nil, err
		}
		if meta.Code != "" && meta.Code != "090001" {
			return nil, MapAPIError(resp.StatusCode, meta.Code, meta.Message).WithQueryID(meta.Handle)
		}
		if err := validateStatementHandleAfterStream(meta, res); err != nil {
			return nil, err
		}
		res.QueryID = meta.Handle
		if meta.PartitionCount <= 1 || res.Truncated {
			return res, nil
		}
		sr := &stmtResp{StatementHandle: meta.Handle}
		sr.ResultSetMetaData.PartitionInfo = make([]struct {
			RowCount int `json:"rowCount"`
		}, meta.PartitionCount)
		return c.fetchRemainingPartitions(ctx, base, token, typ, meta.Handle, sr, res, st, requestID)
	}
	b, err := c.readBody(resp)
	if err != nil {
		return nil, err
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, err
	}
	if sr.Code != "" && sr.Code != "090001" {
		return nil, MapAPIError(resp.StatusCode, sr.Code, sr.Message).WithQueryID(sr.StatementHandle)
	}
	res, err := c.buildResult(&sr, st)
	if err != nil {
		return nil, err
	}
	if err := validateStatementHandle(sr.StatementHandle); err != nil {
		return nil, err
	}
	return c.fetchRemainingPartitions(ctx, base, token, typ, sr.StatementHandle, &sr, res, st, requestID)
}

func (c *Client) fetchRemainingPartitions(ctx context.Context, base, token, typ, handle string, sr *stmtResp, res *Result, st Statement, requestID string) (*Result, error) {
	parts := len(sr.ResultSetMetaData.PartitionInfo)
	curBytes := 0
	for _, row := range res.Rows {
		curBytes += rowBytes(row)
	}
	for p := 1; p < parts; p++ {
		var err error
		curBytes, err = c.appendPartition(ctx, base, token, typ, handle, p, st, res, curBytes)
		if err != nil {
			return nil, err
		}
		if res.Truncated {
			if st.MaxRows > 0 && len(res.Rows) > st.MaxRows {
				res.Rows = res.Rows[:st.MaxRows]
			}
			return res, nil
		}
	}
	return res, nil
}

func (c *Client) appendPartition(ctx context.Context, base, token, typ, handle string, part int, st Statement, res *Result, curBytes int) (int, error) {
	if err := validateStatementHandle(handle); err != nil {
		return curBytes, err
	}
	url := fmt.Sprintf("%s/api/v2/statements/%s?partition=%d", base, handle, part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return curBytes, err
	}
	c.setStmtHeaders(req, token, typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return curBytes, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, err := c.readBody(resp)
		if err != nil {
			return curBytes, err
		}
		return curBytes, parseHTTPError(resp.StatusCode, b)
	}
	if c.shouldStreamStatement(st) {
		_, curBytes, err := c.streamStatementResponse(resp.Body, st, res, curBytes)
		if err != nil {
			if errors.Is(err, ErrResponseTooLarge) && len(res.Rows) > 0 {
				res.Truncated = true
				return curBytes, nil
			}
			return curBytes, err
		}
		return curBytes, nil
	}
	b, err := c.readBody(resp)
	if err != nil {
		return curBytes, err
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return curBytes, err
	}
	cols := res.Columns
	for _, row := range sr.Data {
		var out []any
		for i, cell := range row {
			if cell == nil {
				out = append(out, nil)
				continue
			}
			typName := "TEXT"
			scale := 0
			if i < len(cols) {
				typName = cols[i].Type
				scale = cols[i].Scale
			}
			out = append(out, decodeCell(typName, scale, *cell))
		}
		var trunc bool
		res.Rows, curBytes, trunc = appendRowWithinLimit(res.Rows, out, st.MaxRows, st.MaxBytes, curBytes)
		if trunc {
			res.Truncated = true
			if len(res.Rows) == 0 {
				return curBytes, ErrResponseTooLarge
			}
			break
		}
	}
	return curBytes, nil
}

func (c *Client) pollStatement(ctx context.Context, base, token, typ, handle string, st Statement, requestID string) (*Result, error) {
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
			res, done, err := c.fetchPartition(ctx, base, token, typ, handle, 0, st, requestID)
			if err != nil {
				return nil, err
			}
			if done {
				return res, nil
			}
		}
	}
}

func (c *Client) fetchPartition(ctx context.Context, base, token, typ, handle string, part int, st Statement, requestID string) (*Result, bool, error) {
	if err := validateStatementHandle(handle); err != nil {
		return nil, false, err
	}
	url := fmt.Sprintf("%s/api/v2/statements/%s?partition=%d", base, handle, part)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	c.setStmtHeaders(req, token, typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		return nil, false, nil
	}
	if resp.StatusCode >= 400 {
		b, err := c.readBody(resp)
		if err != nil {
			return nil, false, err
		}
		return nil, false, parseHTTPError(resp.StatusCode, b)
	}
	if c.shouldStreamStatement(st) {
		res := &Result{}
		meta, _, err := c.streamStatementResponse(resp.Body, st, res, 0)
		if err != nil {
			return nil, false, err
		}
		if meta.Code != "" && meta.Code != "090001" && len(res.Rows) == 0 && len(res.Columns) == 0 {
			return nil, false, MapAPIError(resp.StatusCode, meta.Code, meta.Message).WithQueryID(handle)
		}
		if err := validateStatementHandleAfterStream(meta, res); err != nil {
			return nil, false, err
		}
		res.QueryID = meta.Handle
		if meta.PartitionCount <= 1 || res.Truncated {
			return res, true, nil
		}
		sr := &stmtResp{StatementHandle: meta.Handle}
		sr.ResultSetMetaData.PartitionInfo = make([]struct {
			RowCount int `json:"rowCount"`
		}, meta.PartitionCount)
		res, err = c.fetchRemainingPartitions(ctx, base, token, typ, handle, sr, res, st, requestID)
		return res, true, err
	}
	b, err := c.readBody(resp)
	if err != nil {
		return nil, false, err
	}
	var sr stmtResp
	if err := json.Unmarshal(b, &sr); err != nil {
		return nil, false, err
	}
	if sr.Code != "" && sr.Code != "090001" && len(sr.Data) == 0 && len(sr.ResultSetMetaData.RowType) == 0 {
		return nil, false, MapAPIError(resp.StatusCode, sr.Code, sr.Message).WithQueryID(handle)
	}
	res, err := c.buildResult(&sr, st)
	if err != nil {
		return nil, false, err
	}
	parts := len(sr.ResultSetMetaData.PartitionInfo)
	if parts <= 1 {
		return res, true, nil
	}
	res, err = c.fetchRemainingPartitions(ctx, base, token, typ, handle, &sr, res, st, requestID)
	return res, true, err
}

func (c *Client) cancelStatement(parent context.Context, base, token, typ, handle string) error {
	if err := validateStatementHandle(handle); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v2/statements/"+handle+"/cancel", nil)
	if err != nil {
		return err
	}
	c.setStmtHeaders(req, token, typ)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = c.readBody(resp)
	return nil
}

func (c *Client) buildResult(sr *stmtResp, st Statement) (*Result, error) {
	res := &Result{QueryID: sr.StatementHandle}
	for _, col := range sr.ResultSetMetaData.RowType {
		res.Columns = append(res.Columns, Column{Name: col.Name, Type: col.Type, Scale: col.Scale, Precision: col.Precision, Nullable: col.Nullable})
	}
	curBytes := 0
	for _, row := range sr.Data {
		var out []any
		for i, cell := range row {
			if cell == nil {
				out = append(out, nil)
				continue
			}
			colType := "TEXT"
			scale := 0
			if i < len(res.Columns) {
				colType = res.Columns[i].Type
				scale = res.Columns[i].Scale
			}
			out = append(out, decodeCell(colType, scale, *cell))
		}
		var trunc bool
		res.Rows, curBytes, trunc = appendRowWithinLimit(res.Rows, out, st.MaxRows, st.MaxBytes, curBytes)
		if trunc {
			res.Truncated = true
			if st.MaxRows > 0 && len(res.Rows) > st.MaxRows {
				res.Rows = res.Rows[:st.MaxRows]
			}
			break
		}
	}
	return res, nil
}

func parseHTTPError(status int, b []byte) error {
	b = trimBOM(b)
	var sr stmtResp
	if json.Unmarshal(b, &sr) == nil && (sr.Code != "" || sr.Message != "") {
		return MapAPIError(status, sr.Code, sr.Message).WithQueryID(sr.StatementHandle)
	}
	var oauth struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &oauth) == nil && oauth.Error != "" {
		return MapOAuthTokenError(status, oauth.Error, oauth.Message)
	}
	msg := safeHTTPMessage(status, b)
	return MapAPIError(status, "", msg)
}

func lastPathSegment(u string) string {
	u = strings.TrimSuffix(u, "/")
	if i := strings.LastIndex(u, "/"); i >= 0 {
		return u[i+1:]
	}
	return u
}

// ParsePartition is exported for tests.
func ParsePartition(q string) int {
	p, _ := strconv.Atoi(q)
	return p
}
