package core

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const (
	workspaceExportMaxRows  = 1_000_000
	workspaceExportMaxBytes = 256 << 20
)

var errWorkspaceExportCap = errors.New("workspace export cap reached")

// WorkspaceDataExportSummary counts what was written to a workspace data export.
type WorkspaceDataExportSummary struct {
	Apps      int
	Tables    int
	Rows      int
	Bytes     int64
	Truncated bool
}

type workspaceExportManifest struct {
	Workspace  string                      `json:"workspace"`
	ExportedAt string                      `json:"exported_at"`
	Truncated  bool                        `json:"truncated"`
	Apps       []workspaceExportAppSummary `json:"apps"`
}

type workspaceExportAppSummary struct {
	Slug    string                        `json:"slug"`
	Version string                        `json:"version"`
	Tables  []workspaceExportTableSummary `json:"tables"`
}

type workspaceExportTableSummary struct {
	Name string `json:"name"`
	Rows int    `json:"rows"`
}

// ExportWorkspaceData streams a zip of manifest-declared app table CSVs for one
// workspace. Rows are exported as id under RLS (ExportCSV).
func (s *Service) ExportWorkspaceData(ctx context.Context, wsID, wsSlug string, id *Identity, w io.Writer) (WorkspaceDataExportSummary, error) {
	var sum WorkspaceDataExportSummary
	if id.Kind != "" && id.Kind != "internal" {
		return sum, errf(403, "only internal users can export data")
	}
	apps, err := s.ListApps(ctx, wsID)
	if err != nil {
		return sum, err
	}
	// shortcut: on a mid-stream error the zip is left without its central
	// directory (unreadable), because the 200 status is already sent.
	zw := zip.NewWriter(w)

	var totalRows int
	var totalBytes int64
	truncated := false
	exportedAt := time.Now().UTC()
	var manifest workspaceExportManifest
	manifest.Workspace = wsSlug
	manifest.ExportedAt = exportedAt.Format(time.RFC3339)

	for _, app := range apps {
		if truncated {
			break
		}
		rt, err := s.runtimeFor(ctx, app.ID)
		if err != nil {
			return sum, err
		}
		appSum := workspaceExportAppSummary{Slug: app.Slug, Version: app.Version}
		for _, tbl := range rt.M.Tables {
			if truncated {
				break
			}
			if tbl == nil || tbl.Name == "" {
				continue
			}
			if blockedExportTable(tbl.Name) {
				continue
			}
			if totalBytes >= workspaceExportMaxBytes {
				truncated = true
				break
			}
			entry, err := zipCSVEntryName(app.Slug, tbl.Name)
			if err != nil {
				return sum, err
			}
			fw, err := zw.Create(entry)
			if err != nil {
				return sum, err
			}
			cw := &cappedExportWriter{w: fw, total: &totalBytes, max: workspaceExportMaxBytes, truncated: &truncated}
			remain := workspaceExportMaxRows - totalRows
			if remain <= 0 {
				truncated = true
				break
			}
			opts := ExportOpts{Limit: remain}
			rows, err := s.ExportCSV(ctx, app.ID, tbl.Name, cw, opts, id)
			totalRows += rows
			if errors.Is(err, errWorkspaceExportCap) {
				truncated = true
				err = nil
			}
			if err != nil {
				return sum, err
			}
			// shortcut: a table of exactly the remaining row budget is flagged
			// truncated too; exact detection needs ExportCSV to report overflow.
			if rows >= remain {
				truncated = true
			}
			appSum.Tables = append(appSum.Tables, workspaceExportTableSummary{Name: tbl.Name, Rows: rows})
			sum.Tables++
			sum.Rows += rows
		}
		if len(appSum.Tables) > 0 {
			manifest.Apps = append(manifest.Apps, appSum)
			sum.Apps++
		}
	}

	manifest.Truncated = truncated
	sum.Truncated = truncated
	sum.Bytes = totalBytes

	mj, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return sum, err
	}
	mw, err := zw.Create("manifest.json")
	if err != nil {
		return sum, err
	}
	if _, err := mw.Write(mj); err != nil {
		return sum, err
	}
	return sum, zw.Close()
}

func blockedExportTable(name string) bool {
	low := strings.ToLower(name)
	if strings.HasPrefix(low, "flutics") {
		return true
	}
	return strings.Contains(name, "/") || strings.Contains(name, `\`)
}

func zipCSVEntryName(appSlug, table string) (string, error) {
	if strings.ContainsAny(appSlug, `/\`) || strings.ContainsAny(table, `/\`) {
		return "", errf(500, "invalid export path segment")
	}
	return appSlug + "/" + table + ".csv", nil
}

type cappedExportWriter struct {
	w         io.Writer
	total     *int64
	max       int64
	truncated *bool
}

func (c *cappedExportWriter) Write(p []byte) (int, error) {
	if *c.total >= c.max {
		*c.truncated = true
		return 0, errWorkspaceExportCap
	}
	remain := c.max - *c.total
	if int64(len(p)) > remain {
		n, werr := c.w.Write(p[:remain])
		*c.total += int64(n)
		*c.truncated = true
		if werr != nil {
			return n, werr
		}
		return n, errWorkspaceExportCap
	}
	n, err := c.w.Write(p)
	*c.total += int64(n)
	return n, err
}
