package snowflake

import (
	"encoding/json"
	"errors"
	"io"
)

type stmtStreamMeta struct {
	Handle         string
	Code           string
	Message        string
	Columns        []Column
	PartitionCount int
}

type pendingRow struct {
	cells []*string
}

// streamStatementResponse parses a Snowflake statement JSON response, appending
// data rows into res until MaxRows/MaxBytes limits truncate. Parses the full
// top-level object even after truncation so fields after "data" (e.g.
// statementHandle) are captured.
func streamStatementResponse(r io.Reader, st Statement, res *Result, curBytes int, budget *phasedLimitReader) (stmtStreamMeta, int, error) {
	meta := stmtStreamMeta{}
	var pending []pendingRow
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return meta, curBytes, mapStreamReadErr(err, res, budget)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return meta, curBytes, ErrResponseDecode
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return meta, curBytes, finishStreamErr(err, res, budget)
		}
		key, _ := keyTok.(string)
		switch key {
		case "statementHandle":
			if err := dec.Decode(&meta.Handle); err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
		case "code":
			if err := dec.Decode(&meta.Code); err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
		case "message":
			if err := dec.Decode(&meta.Message); err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
		case "resultSetMetaData":
			if err := decodeStreamMetaData(dec, &meta, res); err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
			if len(pending) > 0 {
				var err error
				curBytes, err = flushPendingRows(pending, res, st, curBytes)
				pending = nil
				if err != nil {
					return meta, curBytes, err
				}
			}
		case "data":
			var err error
			curBytes, err = readDataArray(dec, st, res, &meta, &pending, curBytes, budget)
			if err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return meta, curBytes, finishStreamErr(err, res, budget)
			}
		}
	}
	if _, err := dec.Token(); err != nil { // closing }
		return meta, curBytes, finishStreamErr(err, res, budget)
	}
	if len(pending) > 0 {
		if len(res.Columns) == 0 && len(meta.Columns) > 0 {
			for _, col := range meta.Columns {
				res.Columns = append(res.Columns, col)
			}
		}
		var err error
		curBytes, err = flushPendingRows(pending, res, st, curBytes)
		if err != nil {
			return meta, curBytes, err
		}
	}
	return meta, curBytes, nil
}

func decodeStreamMetaData(dec *json.Decoder, meta *stmtStreamMeta, res *Result) error {
	var raw struct {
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
	}
	if err := dec.Decode(&raw); err != nil {
		return err
	}
	meta.PartitionCount = len(raw.PartitionInfo)
	meta.Columns = meta.Columns[:0]
	for _, col := range raw.RowType {
		meta.Columns = append(meta.Columns, Column{
			Name: col.Name, Type: col.Type, Scale: col.Scale, Precision: col.Precision, Nullable: col.Nullable,
		})
	}
	if len(res.Columns) == 0 {
		res.Columns = append(res.Columns, meta.Columns...)
	}
	return nil
}

func readDataArray(dec *json.Decoder, st Statement, res *Result, meta *stmtStreamMeta, pending *[]pendingRow, curBytes int, budget *phasedLimitReader) (int, error) {
	arrTok, err := dec.Token()
	if err != nil {
		return curBytes, mapStreamReadErr(err, res, budget)
	}
	if d, ok := arrTok.(json.Delim); !ok || d != '[' {
		return curBytes, ErrResponseDecode
	}
	colsKnown := len(res.Columns) > 0 || len(meta.Columns) > 0
	for dec.More() {
		var cells []*string
		if err := dec.Decode(&cells); err != nil {
			return curBytes, mapStreamReadErr(err, res, budget)
		}
		if !colsKnown {
			*pending = append(*pending, pendingRow{cells: cells})
			if st.MaxRows > 0 && len(*pending) > st.MaxRows {
				enableStreamDiscard(budget)
				_ = skipRemainingJSONArray(dec)
				return curBytes, nil
			}
			continue
		}
		cols := res.Columns
		if len(cols) == 0 {
			cols = meta.Columns
		}
		curBytes, err = appendDecodedRow(cols, cells, st, res, curBytes)
		if err != nil {
			return curBytes, err
		}
		if res.Truncated {
			enableStreamDiscard(budget)
			_ = skipRemainingJSONArray(dec)
			return curBytes, nil
		}
	}
	if _, err := dec.Token(); err != nil { // closing ]
		return curBytes, mapStreamReadErr(err, res, budget)
	}
	return curBytes, nil
}

func flushPendingRows(pending []pendingRow, res *Result, st Statement, curBytes int) (int, error) {
	cols := res.Columns
	for _, pr := range pending {
		var err error
		curBytes, err = appendDecodedRow(cols, pr.cells, st, res, curBytes)
		if err != nil {
			return curBytes, err
		}
		if res.Truncated {
			return curBytes, nil
		}
	}
	return curBytes, nil
}

func appendDecodedRow(cols []Column, cells []*string, st Statement, res *Result, curBytes int) (int, error) {
	out := decodeRowCells(cols, cells)
	before := len(res.Rows)
	var trunc bool
	res.Rows, curBytes, trunc = appendRowWithinLimit(res.Rows, out, st.MaxRows, st.MaxBytes, curBytes)
	if trunc {
		if before == 0 && len(res.Rows) == 0 {
			return curBytes, ErrResponseTooLarge
		}
		res.Truncated = true
		if st.MaxRows > 0 && len(res.Rows) > st.MaxRows {
			res.Rows = res.Rows[:st.MaxRows]
		}
	}
	return curBytes, nil
}

func skipRemainingJSONArray(dec *json.Decoder) error {
	for dec.More() {
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func enableStreamDiscard(budget *phasedLimitReader) {
	if budget != nil {
		budget.EnableDiscard()
	}
}

func finishStreamErr(err error, res *Result, budget *phasedLimitReader) error {
	if err == nil {
		return nil
	}
	if res.Truncated && len(res.Rows) > 0 {
		return nil
	}
	return mapStreamReadErr(err, res, budget)
}

func mapStreamReadErr(err error, res *Result, budget *phasedLimitReader) error {
	if err == nil {
		return nil
	}
	if res.Truncated && len(res.Rows) > 0 {
		return nil
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		if budget != nil && budget.AtCollectLimit() {
			return ErrResponseTooLarge
		}
		return ErrResponseDecode
	}
	var syntax *json.SyntaxError
	if errors.As(err, &syntax) {
		return ErrResponseDecode
	}
	return err
}

func decodeRowCells(cols []Column, cells []*string) []any {
	out := make([]any, 0, len(cells))
	for i, cell := range cells {
		if cell == nil {
			out = append(out, nil)
			continue
		}
		colType := "TEXT"
		scale := 0
		if i < len(cols) {
			colType = cols[i].Type
			scale = cols[i].Scale
		}
		out = append(out, decodeCell(colType, scale, *cell))
	}
	return out
}

func statementHandleRequired(meta stmtStreamMeta, res *Result) bool {
	if res.Truncated {
		return false
	}
	return meta.PartitionCount > 1
}

func validateStatementHandleAfterStream(meta stmtStreamMeta, res *Result) error {
	if meta.Handle != "" {
		return validateStatementHandle(meta.Handle)
	}
	if statementHandleRequired(meta, res) {
		return validateStatementHandle("")
	}
	return nil
}

func (c *Client) shouldStreamStatement(st Statement) bool {
	return st.MaxBytes > 0 || st.MaxRows > 0
}

func (c *Client) streamStatementResponse(body io.Reader, st Statement, res *Result, curBytes int) (stmtStreamMeta, int, error) {
	max := c.MaxResponseBytes
	if max <= 0 {
		max = DefaultMaxResponseBytes
	}
	collect := int64(max) + ResponseReadSlack
	budget := newPhasedLimitReader(body, collect, StreamDiscardMaxBytes)
	return streamStatementResponse(budget, st, res, curBytes, budget)
}
