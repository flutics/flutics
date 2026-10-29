package sftest

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	handleSync  = "11111111-1111-4111-8111-111111111111"
	handleAsync = "22222222-2222-4222-8222-222222222222"
	handlePart  = "33333333-3333-4333-8333-333333333333"
)

// Server is a minimal Snowflake SQL API and OAuth mock.
type Server struct {
	HTTP *httptest.Server
	mu   sync.Mutex
	Last struct {
		Role, Warehouse, SQL, QueryTag string
		Binds                          map[string]any
	}
	CancelCount       atomic.Int32
	asyncFirst        atomic.Bool
	TokenRefreshHits  atomic.Int32
	LastTokenForm     url.Values
	LastPostBody      []byte
	lastCodeChallenge string
	hugePartition0    string
}

func New() *Server {
	s := &Server{}
	s.HTTP = httptest.NewServer(http.HandlerFunc(s.handle))
	return s
}

func (s *Server) Close() { s.HTTP.Close() }

func (s *Server) ResetAsync() { s.asyncFirst.Store(false) }

func (s *Server) SetHugePartition0(cell string) {
	s.mu.Lock()
	s.hugePartition0 = cell
	s.mu.Unlock()
}

func (s *Server) ClearHugePartition0() {
	s.mu.Lock()
	s.hugePartition0 = ""
	s.mu.Unlock()
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/oauth/token-request":
		s.token(w, r)
		return
	case r.URL.Path == "/oauth/authorize":
		s.mu.Lock()
		s.lastCodeChallenge = r.URL.Query().Get("code_challenge")
		s.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method == http.MethodPost && len(r.URL.Path) > 20 && strings.HasSuffix(r.URL.Path, "/cancel") {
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
	rawBody, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.LastPostBody = append([]byte(nil), rawBody...)
	s.mu.Unlock()
	var body map[string]any
	json.Unmarshal(rawBody, &body)
	s.mu.Lock()
	s.Last.SQL, _ = body["statement"].(string)
	s.Last.Role, _ = body["role"].(string)
	s.Last.Warehouse, _ = body["warehouse"].(string)
	s.Last.Binds, _ = body["bindings"].(map[string]any)
	if p, ok := body["parameters"].(map[string]any); ok {
		s.Last.QueryTag, _ = p["QUERY_TAG"].(string)
	}
	sql := s.Last.SQL
	s.mu.Unlock()

	if sql == "SF_ERROR" {
		w.WriteHeader(422)
		json.NewEncoder(w).Encode(map[string]string{"code": "100001", "message": "compile error"})
		return
	}
	if sql == "SF_HUGE_PART0" {
		s.mu.Lock()
		cell := s.hugePartition0
		s.mu.Unlock()
		resp := map[string]any{
			"statementHandle": handlePart,
			"resultSetMetaData": map[string]any{
				"rowType":       []map[string]any{{"name": "N", "type": "TEXT", "scale": 0, "nullable": false}},
				"partitionInfo": []map[string]any{{"rowCount": 1}},
			},
			"data": [][]*string{{strPtr(cell)}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	if sql == "SF_HUGE_PART" {
		resp := map[string]any{
			"statementHandle": handlePart,
			"resultSetMetaData": map[string]any{
				"rowType":       []map[string]any{{"name": "N", "type": "TEXT", "scale": 0, "nullable": false}},
				"partitionInfo": []map[string]any{{"rowCount": 1}, {"rowCount": 1}},
			},
			"data": [][]*string{{strPtr("small")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	if sql == "SF_SYNC_PART" {
		resp := map[string]any{
			"statementHandle": handlePart,
			"resultSetMetaData": map[string]any{
				"rowType":       []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
				"partitionInfo": []map[string]any{{"rowCount": 1}, {"rowCount": 1}, {"rowCount": 1}},
			},
			"data": [][]*string{{strPtr("1")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	if s.asyncFirst.CompareAndSwap(false, true) && sql == "SF_ASYNC" {
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"statementHandle": handleAsync})
		return
	}
	if sql == "SF_ASYNC_PART" {
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"statementHandle": handlePart})
		return
	}
	resp := map[string]any{
		"statementHandle": handleSync,
		"resultSetMetaData": map[string]any{
			"rowType": []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
		},
		"data": [][]*string{{strPtr("42")}},
	}
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) partition(w http.ResponseWriter, r *http.Request) {
	part := r.URL.Query().Get("partition")
	sql := s.Last.SQL
	if sql == "SF_SYNC_PART" || sql == "SF_ASYNC_PART" || sql == "SF_HUGE_PART" {
		if part == "0" && sql == "SF_ASYNC_PART" {
			resp := map[string]any{
				"statementHandle": handlePart,
				"resultSetMetaData": map[string]any{
					"rowType":       []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
					"partitionInfo": []map[string]any{{"rowCount": 1}, {"rowCount": 1}, {"rowCount": 1}},
				},
				"data": [][]*string{{strPtr("1")}},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		if part == "0" && sql == "SF_SYNC_PART" {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		n, _ := strconv.Atoi(part)
		if n >= 1 && n <= 2 && (sql == "SF_SYNC_PART" || sql == "SF_ASYNC_PART") {
			val := strconv.Itoa(n + 1)
			resp := map[string]any{
				"data": [][]*string{{strPtr(val)}},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		if n == 1 && sql == "SF_HUGE_PART" {
			big := strings.Repeat("x", 2<<20)
			resp := map[string]any{
				"data": [][]*string{{strPtr(big)}},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
	}
	if part == "0" && sql == "SF_ASYNC" {
		resp := map[string]any{
			"statementHandle": handleAsync,
			"resultSetMetaData": map[string]any{
				"rowType":       []map[string]any{{"name": "N", "type": "FIXED", "scale": 0, "nullable": false}},
				"partitionInfo": []map[string]any{{"rowCount": 1}, {"rowCount": 1}},
			},
			"data": [][]*string{{strPtr("1")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	if part == "1" && sql == "SF_ASYNC" {
		resp := map[string]any{
			"data": [][]*string{{strPtr("2")}},
		}
		json.NewEncoder(w).Encode(resp)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	s.LastTokenForm = r.Form
	if r.Form.Get("grant_type") == "refresh_token" {
		s.TokenRefreshHits.Add(1)
	}
	if r.Form.Get("grant_type") == "authorization_code" {
		ver := strings.TrimSpace(r.Form.Get("code_verifier"))
		if ver == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "message": "PKCE verification failed"})
			return
		}
		s.mu.Lock()
		want := s.lastCodeChallenge
		s.mu.Unlock()
		if want != "" {
			if pkceChallenge(ver) != want {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "message": "PKCE verification failed"})
				return
			}
		} else if ver == "wrong" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "message": "PKCE verification failed"})
			return
		}
	}
	if r.Form.Get("refresh_token") == "bad-grant" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant", "message": "refresh revoked"})
		return
	}
	if r.Form.Get("refresh_token") == "server-error" {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": "server_error", "message": "upstream down"})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{
		"access_token":  "access-mock",
		"refresh_token": "refresh-mock",
		"token_type":    "Bearer",
		"expires_in":    3600,
	})
}

func strPtr(s string) *string { return &s }

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
