package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/rbac"
)

func seedWorkspaceExportCompanies(t *testing.T, e *env) {
	t.Helper()
	owner := e.login("owner")
	csv := "name,domain,segment\nNorthwind,northwind.test,smb\n"
	base := "/api/v1/w/ws-a/apps/fixture-crm/tables/companies"
	resp := owner.req("POST", base+"/import", strings.NewReader(csv), "text/csv")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("seed import: %d %s", resp.StatusCode, b)
	}
}

func postWorkspaceExport(c *client) (int, []byte, http.Header) {
	resp := c.req("POST", "/api/v1/workspaces/ws-a/export", nil, "")
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

func parseExportZip(t *testing.T, b []byte) (manifest map[string]any, files map[string][]byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	files = map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = data
	}
	raw, ok := files["manifest.json"]
	if !ok {
		t.Fatal("manifest.json missing")
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	return manifest, files
}

func TestWorkspaceExportForbiddenForMember(t *testing.T) {
	e := setup(t)
	if st, _, _ := postWorkspaceExport(e.login("member")); st != 403 {
		t.Fatalf("member: want 403, got %d", st)
	}
}

func TestWorkspaceExportAdminZip(t *testing.T) {
	e := setup(t)
	seedWorkspaceExportCompanies(t, e)
	st, body, h := postWorkspaceExport(e.login("admin"))
	if st != 200 || len(body) < 100 {
		t.Fatalf("export: %d len=%d", st, len(body))
	}
	if h.Get("Content-Type") != "application/zip" || !strings.Contains(h.Get("Content-Disposition"), "flutics-ws-a-export-") {
		t.Fatalf("headers: %#v", h)
	}
	manifest, files := parseExportZip(t, body)
	if manifest["workspace"] != "ws-a" {
		t.Fatalf("workspace: %v", manifest["workspace"])
	}
	if _, ok := manifest["exported_at"].(string); !ok {
		t.Fatalf("exported_at missing: %v", manifest["exported_at"])
	}
	csv, ok := files["fixture-crm/companies.csv"]
	if !ok {
		t.Fatalf("missing companies csv, keys: %v", keys(files))
	}
	if !strings.Contains(string(csv), "Northwind") {
		t.Fatalf("csv: %s", csv)
	}
	var n int
	must(t, e.svc.DB.QueryRow(ctx, `select count(*)::int from flutics.audit_events where workspace_id = $1 and action = 'workspace.export' and outcome = 'ok'`, e.wsA.ID).Scan(&n))
	if n < 1 {
		t.Fatal("workspace.export audit missing")
	}
}

func TestWorkspaceExportCrossWorkspaceIsolation(t *testing.T) {
	e := setup(t)
	seedWorkspaceExportCompanies(t, e)
	raw, err := os.ReadFile("testdata/fixture-crm/flutics.yaml")
	must(t, err)
	yaml := []byte(strings.ReplaceAll(string(raw), "fixture-crm", "partner-crm"))
	perms, _ := rbac.Effective(ctx, e.svc.DB, e.users["outsider"].ID, e.wsB.ID)
	_, err = e.svc.Publish(ctx, core.PublishInput{
		WorkspaceID: e.wsB.ID, ManifestYAML: yaml, Bundle: []byte("export default function App(){return null}"),
		ActorID: e.users["outsider"].ID, Perms: perms, Trigger: "test",
	})
	must(t, err)
	csv := "name,domain,segment\nSouthline,southline.test,enterprise\n"
	resp := e.login("outsider").req("POST", "/api/v1/w/ws-b/apps/partner-crm/tables/companies/import", strings.NewReader(csv), "text/csv")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("ws-b import: %d", resp.StatusCode)
	}

	_, files := parseExportZip(t, mustZip(t, e.login("admin")))
	if _, ok := files["partner-crm/companies.csv"]; ok {
		t.Fatal("ws-b app present in ws-a export")
	}
	if strings.Contains(string(files["fixture-crm/companies.csv"]), "Southline") {
		t.Fatal("ws-b row leaked into ws-a export")
	}
}

func TestWorkspaceExportNoInternalPaths(t *testing.T) {
	e := setup(t)
	_, files := parseExportZip(t, mustZip(t, e.login("owner")))
	for name := range files {
		low := strings.ToLower(name)
		if strings.Contains(low, "flutics") || strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "session") {
			t.Fatalf("forbidden zip entry %q", name)
		}
	}
}

func TestWorkspaceExportRateLimit(t *testing.T) {
	e := setup(t)
	e.svc.Limiter.Disabled = false
	e.svc.Cfg.DisableRateLimit = false
	t.Cleanup(func() { e.svc.Limiter.Disabled = true })
	admin := e.login("admin")
	var last int
	for i := 0; i < 4; i++ {
		last, _, _ = postWorkspaceExport(admin)
	}
	if last != 429 {
		t.Fatalf("want 429 on 4th export, got %d", last)
	}
	var outcome string
	must(t, e.svc.DB.QueryRow(ctx, `select outcome from flutics.audit_events where workspace_id = $1 and action = 'workspace.export' order by ts desc limit 1`, e.wsA.ID).Scan(&outcome))
	if outcome != "error" {
		t.Fatalf("rate limit audit outcome: %q", outcome)
	}
}

func mustZip(t *testing.T, c *client) []byte {
	t.Helper()
	st, b, _ := postWorkspaceExport(c)
	if st != 200 {
		t.Fatalf("export: %d", st)
	}
	return b
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
