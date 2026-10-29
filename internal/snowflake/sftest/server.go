package sftest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
)

// Server is a minimal Snowflake SQL API and OAuth mock.
type Server struct {
	HTTP *httptest.Server
	mu   sync.Mutex
	Last struct {
		Role, Warehouse, SQL, QueryTag string
	}
	CancelCount atomic.Int32
	asyncFirst  atomic.Bool
}

func New() *Server {
	s := &Server{}
	s.HTTP = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *Server) Close() { s.HTTP.Close() }

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/oauth/token-request":
		s.token(w, r)
		return
	case r.URL.Path == "/oauth/authorize":
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method == http.MethodPost && len(r.URL.Path) > 20 && r.URL.Path[len(r.URL.Path)-7:] == "/cancel" {
		s.CancelCount.Add(1)
		w.WriteHeader(http.StatusOK)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v2/statements/") && r.Method == http.MethodGet {
		s.partition(w, r)
		return
	}
	if r.URL.Path != "/api/v2/statements" || r.Method != http.MethodPost {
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
	if s.asyncFirst.CompareAndSwap(false, true) && s.Last.SQL == "SF_ASYNC" {
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"statementHandle": "async-handle"})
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

func (s *Server) partition(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("partition") == "0" && s.Last.SQL == "SF_ASYNC" {
		resp := map[string]any{
			"statementHandle": "async-handle",
			"resultSetMetaData": map[string]any{
				"rowType":       []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
				"partitionInfo": []map[string]any{{"rowCount": 1}, {"rowCount": 1}},
			},
			"data": [][]*string{{strPtr("1")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	if r.URL.Query().Get("partition") == "1" {
		resp := map[string]any{
			"resultSetMetaData": map[string]any{"rowType": []map[string]any{{"name": "N", "type": "FIXED"}}},
			"data":              [][]*string{{strPtr("2")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	json.NewEncoder(w).Encode(map[string]any{
		"access_token":  "access-mock",
		"refresh_token": "refresh-mock",
		"token_type":    "Bearer",
		"expires_in":    3600,
	})
}

func strPtr(s string) *string { return &s }
