package server

import (
	"encoding/json"
	"errors"
	"net/http"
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
