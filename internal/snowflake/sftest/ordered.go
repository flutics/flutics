package sftest

import (
	"fmt"
	"io"
	"net/http"
	"strings"
)

const handleStream = "44444444-4444-4444-8444-444444444444"

// HandleStream is the statement handle used by streaming-order mock responses.
const HandleStream = handleStream

func fixedMeta(partitions int) string {
	parts := make([]string, partitions)
	for i := range parts {
		parts[i] = `{"rowCount":1}`
	}
	return fmt.Sprintf(`{"rowType":[{"name":"N","type":"FIXED","scale":0,"precision":38,"nullable":false}],"partitionInfo":[%s]}`, strings.Join(parts, ","))
}

func textMeta(partitions int) string {
	parts := make([]string, partitions)
	for i := range parts {
		parts[i] = `{"rowCount":1}`
	}
	return fmt.Sprintf(`{"rowType":[{"name":"N","type":"TEXT","scale":0,"precision":16777216,"nullable":false}],"partitionInfo":[%s]}`, strings.Join(parts, ","))
}

func dataRows(vals ...string) string {
	var rows []string
	for _, v := range vals {
		rows = append(rows, fmt.Sprintf(`["%s"]`, v))
	}
	return "[" + strings.Join(rows, ",") + "]"
}

// writeOrderedStatement emits JSON in Snowflake SQL API field order.
func writeOrderedStatement(w io.Writer, metaJSON, dataJSON, handle, code, message string) {
	if code == "" {
		code = "090001"
	}
	if message == "" {
		message = "Statement executed successfully."
	}
	fmt.Fprintf(w, `{"resultSetMetaData":%s,"data":%s,"code":%q,"statementStatusUrl":%q,"requestId":"mock-req-id","sqlState":"00000","statementHandle":%q,"message":%q,"createdOn":1700000000000}`,
		metaJSON, dataJSON, code, "/api/v2/statements/"+handle, handle, message)
}

func writeOrderedStatementTail(w io.Writer, metaJSON, dataJSON, handle, tailField string) {
	fmt.Fprintf(w, `{"resultSetMetaData":%s,"data":%s,"code":"090001","statementStatusUrl":%q,"requestId":"mock-req-id","sqlState":"00000","statementHandle":%q,"message":"ok",%s}`,
		metaJSON, dataJSON, "/api/v2/statements/"+handle, handle, tailField)
}

func (s *Server) writeStreamTruncRows(w http.ResponseWriter) {
	writeOrderedStatement(w, fixedMeta(1), dataRows("1", "2", "3"), handleStream, "", "")
}

func (s *Server) writeStreamTruncBytes(w http.ResponseWriter) {
	a := strings.Repeat("a", 400)
	b := strings.Repeat("b", 400)
	writeOrderedStatement(w, fixedMeta(1), dataRows(a, b, "c"), handleStream, "", "")
}

func (s *Server) writeStreamDataFirst(w http.ResponseWriter) {
	data := `[["1"]]`
	metaTS := `{"rowType":[{"name":"N","type":"FIXED","scale":0,"precision":38,"nullable":false}],"partitionInfo":[{"rowCount":1}]}`
	fmt.Fprintf(w, `{"data":%s,"resultSetMetaData":%s,"code":"090001","statementStatusUrl":%q,"requestId":"mock-req-id","sqlState":"00000","statementHandle":%q,"message":"ok","createdOn":1}`,
		data, metaTS, "/api/v2/statements/"+handleStream, handleStream)
}

func (s *Server) writeStreamHugeTail(w http.ResponseWriter) {
	huge := strings.Repeat("z", 3<<20)
	writeOrderedStatementTail(w, fixedMeta(1), dataRows("1"), handleStream, fmt.Sprintf(`"createdOn":%q`, huge))
}
