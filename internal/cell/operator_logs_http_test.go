package cell

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/flutics/flutics/internal/config"
	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/opslog"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/testdb"
)

func operatorLogsHarness(t *testing.T, cellMode bool) (*httptest.Server, string, *opslog.Store) {
	t.Helper()
	pool, cfg, st := testdb.Open(t, "oplogs_http")
	if c, err := config.LoadCell(); err == nil {
		cfg.Cell = c
	}
	cfg.Cell.Mode = cellMode
	adminPlain := "cell-admin-secret-token--------"
	sum := sha256.Sum256([]byte(adminPlain))
	cfg.Cell.AdminTokenSHA256 = hex.EncodeToString(sum[:])
	svc := core.New(pool, st, cfg)
	tok, err := ParseAdminTokenSHA256(cfg.Cell.AdminTokenSHA256)
	if err != nil {
		t.Fatal(err)
	}
	var store *opslog.Store
	if cellMode {
		store = opslog.NewStore(pool, 7, nil)
		store.Start(org.WithSystem(context.Background()))
		t.Cleanup(func() { time.Sleep(100 * time.Millisecond) })
	}
	mux := http.NewServeMux()
	(&Admin{Svc: svc, TokenSHA256: tok, OperatorLogs: store}).Mount(mux, cellMode)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, adminPlain, store
}

func TestOperatorLogsHTTPAuth(t *testing.T) {
	srv, tok, _ := operatorLogsHarness(t, true)
	ok := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(ok, authReq(http.MethodGet, srv.URL+"/_cell/v1/operator/logs", tok, nil))
	if ok.Code != http.StatusOK {
		t.Fatalf("signed: %d %s", ok.Code, ok.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(ok.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok2 := body["entries"]; !ok2 {
		t.Fatalf("missing entries: %#v", body)
	}
	bad := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(bad, authReq(http.MethodGet, srv.URL+"/_cell/v1/operator/logs", "", nil))
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned: %d", bad.Code)
	}
}

func TestOperatorLogsHTTP404WhenCellOff(t *testing.T) {
	srv, tok, _ := operatorLogsHarness(t, false)
	rr := httptest.NewRecorder()
	srv.Config.Handler.ServeHTTP(rr, authReq(http.MethodGet, srv.URL+"/_cell/v1/operator/logs", tok, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("cell off: %d", rr.Code)
	}
}
