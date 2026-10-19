package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meadow-platform/meadow/internal/core"
)

func TestWriteErrStructuredEnvelope(t *testing.T) {
	rec := &recordingWriter{header: http.Header{}}
	writeErr(rec, &core.Error{Status: 403, Code: "forbidden", Msg: "not permitted by row-level security on notes"})
	if rec.status != 403 {
		t.Fatalf("status %d", rec.status)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.body, &body); err != nil {
		t.Fatal(err)
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok || errObj["code"] != "forbidden" {
		t.Fatalf("body: %v", body)
	}
}

type recordingWriter struct {
	header http.Header
	status int
	body   []byte
}

func (w *recordingWriter) Header() http.Header { return w.header }
func (w *recordingWriter) Write(b []byte) (int, error) {
	w.body = append(w.body, b...)
	return len(b), nil
}
func (w *recordingWriter) WriteHeader(status int) { w.status = status }
