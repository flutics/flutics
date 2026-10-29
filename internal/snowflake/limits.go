package snowflake

import "encoding/json"

func rowBytes(row []any) int {
	b, err := json.Marshal(row)
	if err != nil {
		return 0
	}
	return len(b)
}

func appendRowWithinLimit(rows [][]any, row []any, maxRows, maxBytes, curBytes int) ([][]any, int, bool) {
	if maxRows > 0 && len(rows) >= maxRows {
		return rows, curBytes, true
	}
	rb := rowBytes(row)
	if maxBytes > 0 && curBytes+rb > maxBytes {
		if len(rows) == 0 {
			return rows, curBytes, true
		}
		return rows, curBytes, true
	}
	rows = append(rows, row)
	return rows, curBytes + rb, false
}
