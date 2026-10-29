package sftest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
)

// Server is a minimal Snowflake SQL API mock.
type Server struct {
	HTTP *httptest.Server
	mu   sync.Mutex
	Last struct {
		Role, Warehouse, SQL, QueryTag string
	}
}

func New() *Server {
	s := &Server{}
	s.HTTP = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *Server) Close() { s.HTTP.Close() }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/api/v2/statements" {
		http.NotFound(w, r)
		return
	}
	var body map[string]any
	json.NewDecoder(r.Body).Decode(&body)
	s.mu.Lock()
	s.Last.SQL, _ = body["statement"].(string)
	s.Last.Role, _ = body["role"].(string)
	s.Last.Warehouse, _ = body["warehouse"].(string)
	if p, ok := body["parameters"].(map[string]any); ok {
		s.Last.QueryTag, _ = p["QUERY_TAG"].(string)
	}
	s.mu.Unlock()
	if s.Last.SQL == "SF_ERROR" {
		w.WriteHeader(422)
		json.NewEncoder(w).Encode(map[string]string{"code": "100001", "message": "compile error"})
		return
	}
	resp := map[string]any{
		"statementHandle": "01abc",
		"resultSetMetaData": map[string]any{
			"rowType": []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
		},
		"data": [][]*string{{strPtr("42")}},
	}
	json.NewEncoder(w).Encode(resp)
}

func strPtr(s string) *string { return &s }
