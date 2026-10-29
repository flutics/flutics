package snowflake

import (
	"encoding/json"
	"io"
)

type stmtStreamMeta struct {
	Handle         string
	Code           string
	Message        string
	Columns        []Column
	PartitionCount int
}

// streamStatementResponse parses a Snowflake statement JSON response, appending
// data rows into res until MaxRows/MaxBytes limits truncate. If the first row
// alone exceeds MaxBytes, returns ErrResponseTooLarge.
func streamStatementResponse(r io.Reader, st Statement, res *Result, curBytes int) (stmtStreamMeta, int, error) {
	meta := stmtStreamMeta{}
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return meta, curBytes, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return meta, curBytes, io.ErrUnexpectedEOF
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return meta, curBytes, err
		}
		key, _ := keyTok.(string)
		switch key {
		case "statementHandle":
			if err := dec.Decode(&meta.Handle); err != nil {
				return meta, curBytes, err
			}
		case "code":
			if err := dec.Decode(&meta.Code); err != nil {
				return meta, curBytes, err
			}
		case "message":
			if err := dec.Decode(&meta.Message); err != nil {
				return meta, curBytes, err
			}
		case "resultSetMetaData":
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
				return meta, curBytes, err
			}
			meta.PartitionCount = len(raw.PartitionInfo)
			if len(res.Columns) == 0 {
				for _, col := range raw.RowType {
					meta.Columns = append(meta.Columns, Column{
						Name: col.Name, Type: col.Type, Scale: col.Scale, Precision: col.Precision, Nullable: col.Nullable,
					})
					res.Columns = append(res.Columns, meta.Columns[len(meta.Columns)-1])
				}
			} else {
				for _, col := range raw.RowType {
					meta.Columns = append(meta.Columns, Column{
						Name: col.Name, Type: col.Type, Scale: col.Scale, Precision: col.Precision, Nullable: col.Nullable,
					})
				}
			}
		case "data":
			arrTok, err := dec.Token()
			if err != nil {
				return meta, curBytes, err
			}
			if d, ok := arrTok.(json.Delim); !ok || d != '[' {
				return meta, curBytes, io.ErrUnexpectedEOF
			}
			cols := res.Columns
			if len(cols) == 0 && len(meta.Columns) > 0 {
				cols = meta.Columns
			}
			for dec.More() {
				var cells []*string
				if err := dec.Decode(&cells); err != nil {
					return meta, curBytes, err
				}
				out := decodeRowCells(cols, cells)
				var trunc bool
				before := len(res.Rows)
				res.Rows, curBytes, trunc = appendRowWithinLimit(res.Rows, out, st.MaxRows, st.MaxBytes, curBytes)
				if trunc {
					if before == 0 && len(res.Rows) == 0 {
						return meta, curBytes, ErrResponseTooLarge
					}
					res.Truncated = true
					if st.MaxRows > 0 && len(res.Rows) > st.MaxRows {
						res.Rows = res.Rows[:st.MaxRows]
					}
					return meta, curBytes, nil
				}
			}
			if _, err := dec.Token(); err != nil { // closing ]
				return meta, curBytes, err
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return meta, curBytes, err
			}
		}
	}
	if _, err := dec.Token(); err != nil { // closing }
		return meta, curBytes, err
	}
	return meta, curBytes, nil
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

func (c *Client) shouldStreamStatement(st Statement) bool {
	return st.MaxBytes > 0 || st.MaxRows > 0
}
