package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

// importMaxBody caps one CSV upload (the default request cap is far smaller).
const importMaxBody = 64 << 20

func isImportPath(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/import") && strings.Contains(r.URL.Path, "/tables/")
}

// importCSV: POST /w/{ws}/apps/{slug}/tables/{table}/import. The body is the raw
// CSV. Query: dry_run=true, agent=true (MCP: requires agent: all), key=<unique column>, action=<declared insert_data or upserting merge_data action; default: the table's only one>, mapping=<JSON {header: column}>.
func (s *Server) importCSV(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil {
		return err
	}
	if c.P.Kind == "app" {
		perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
		if err != nil {
			return err
		}
		if err := s.appAccess(ctx, c.P.UserID, a, true, perms); err != nil {
			return err
		}
	} else if err := s.ensureAppRuntimeAccess(c, a, true); err != nil {
		return err
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	q := c.R.URL.Query()
	o := core.ImportOpts{Key: q.Get("key"), Action: q.Get("action"), DryRun: q.Get("dry_run") == "true", Agent: q.Get("agent") == "true"}
	if m := q.Get("mapping"); m != "" {
		if err := json.Unmarshal([]byte(m), &o.Mapping); err != nil {
			return &core.Error{Status: 400, Msg: "mapping must be a JSON object of CSV header to column"}
		}
	}
	res, err := s.Svc.ImportCSV(ctx, a.ID, c.Param("table"), c.R.Body, o, id)
	if err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			return &core.Error{Status: 413, Msg: "CSV is larger than 64 MB; split the file"}
		}
		return err
	}
	return c.OK(res)
}

// exportCSV: GET /w/{ws}/apps/{slug}/tables/{table}/export.csv, streamed. Query:
// columns=a,b  f.<column>=<value> (repeatable)  q=<text>  sort=<column>|-<column>
// limit=<rows>  agent=true (MCP: refused when the app says agent: none).
func (s *Server) exportCSV(c *Ctx) error {
	ctx := c.R.Context()
	a, err := s.rtAppFromPath(c)
	if err != nil {
		return err
	}
	if c.P.Kind == "app" {
		perms, err := rbac.Effective(ctx, s.Svc.DB, c.P.UserID, a.WorkspaceID)
		if err != nil {
			return err
		}
		if err := s.appAccess(ctx, c.P.UserID, a, false, perms); err != nil {
			return err
		}
	} else if err := s.ensureAppRuntimeAccess(c, a, false); err != nil {
		return err
	}
	id, err := s.runtimeIdentity(c, c.WS.ID)
	if err != nil {
		return err
	}
	q := c.R.URL.Query()
	o := core.ExportOpts{Q: q.Get("q"), Sort: q.Get("sort"), Agent: q.Get("agent") == "true", Filter: map[string]string{}}
	if v := q.Get("columns"); v != "" {
		o.Columns = strings.Split(v, ",")
	}
	if v := q.Get("limit"); v != "" {
		if o.Limit, err = strconv.Atoi(v); err != nil || o.Limit < 1 {
			return &core.Error{Status: 400, Msg: "limit must be a positive integer"}
		}
	}
	for k, v := range q {
		if col, ok := strings.CutPrefix(k, "f."); ok {
			o.Filter[col] = v[0]
		}
	}
	table := c.Param("table")
	o.OnStart = func() {
		h := c.W.Header()
		h.Set("Content-Type", "text/csv; charset=utf-8")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": table + ".csv"}))
		h.Set("Cache-Control", "no-store")
	}
	_, err = s.Svc.ExportCSV(ctx, a.ID, table, flushWriter{c.W}, o, id)
	return err // a failure after the first byte can only truncate the stream
}

// flushWriter pushes each Write to the client so a large export streams.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	http.NewResponseController(f.w).Flush() // unwraps middleware writers; best effort
	return n, err
}
