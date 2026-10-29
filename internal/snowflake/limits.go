package snowflake

import "encoding/json"

func rowBytes(row []any) int {
	b, err := json.Marshal(row)
	if err != nil {
		return 0
	}
	return len(b)
}

func appendRowWithinLimit(rows [][]any, row []any, maxRows, maxBytes, curBytes int) ([][]any, int, bool, bool) {
	truncated := false
	if maxRows > 0 && len(rows) >= maxRows {
		return rows, curBytes, true, true
	}
	rb := rowBytes(row)
	if maxBytes > 0 && curBytes+rb > maxBytes && len(rows) > 0 {
		return rows, curBytes, true, true
	}
	if maxBytes > 0 && curBytes+rb > maxBytes && len(rows) == 0 {
		truncated = true
	}
	rows = append(rows, row)
	return rows, curBytes + rb, truncated, truncated
}
