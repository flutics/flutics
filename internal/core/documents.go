package core

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg" // logo formats accepted by pdfdoc
	_ "image/png"
	"regexp"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/pdfdoc"
)

var documentID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,40}$`)

// SetDocument declares (or replaces) a PDF template for an app. The template
// is HTML with {{column}} placeholders filled from the rows of a declared
// query. Callers must already hold apps update permission.
func (s *Service) SetDocument(ctx context.Context, appID, id, template, queryID, filename string) error {
	if !documentID.MatchString(id) {
		return errf(400, "document id must be lowercase letters, digits and underscores")
	}
	if strings.TrimSpace(template) == "" || len(template) > pdfdoc.MaxTemplateBytes {
		return errf(400, "template is required and at most %d bytes", pdfdoc.MaxTemplateBytes)
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return err
	}
	if rt.C.Queries[queryID] == nil {
		return errf(400, "query %q is not declared in %s's manifest", queryID, rt.Slug)
	}
	filename = sanitizeDownloadName(strings.TrimSpace(filename))
	if filename == "" {
		filename = id + ".pdf"
	}
	_, err = s.DB.Exec(ctx, `insert into flutics.app_documents(app_id, org_id, id, template, query_id, filename)
		values ($1, (select a.org_id from flutics.apps a where a.id = $1), $2, $3, $4, $5)
		on conflict (app_id, id) do update set template = $3, query_id = $4, filename = $5, updated_at = now()`,
		appID, id, template, queryID, filename)
	return err
}

// RenderDocument runs the document's query as the caller (so the app's RLS
// decides which rows appear), fills the template with escaped values, renders
// the PDF with org branding and stages it as a signed, short-lived download.
func (s *Service) RenderDocument(ctx context.Context, appID, docID string, args map[string]any, id *Identity) (url string, exp time.Time, filename string, err error) {
	if id == nil {
		return "", time.Time{}, "", errf(401, "identity required")
	}
	var tmpl, queryID string
	err = s.DB.QueryRow(ctx, `select template, query_id, filename from flutics.app_documents where app_id = $1 and id = $2`, appID, docID).Scan(&tmpl, &queryID, &filename)
	if noRows(err) {
		return "", time.Time{}, "", ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, "", err
	}
	res, err := s.RunQuery(ctx, appID, queryID, args, id)
	if err != nil {
		return "", time.Time{}, "", err
	}
	if res.Truncated {
		return "", time.Time{}, "", errf(422, "document data exceeds the query row or byte limit")
	}
	rows := make([]map[string]string, len(res.Rows))
	for i, r := range res.Rows {
		rows[i] = make(map[string]string, len(r))
		for k, v := range r {
			if v != nil {
				rows[i][k] = fmt.Sprint(v)
			}
		}
	}
	opt, scalars := s.documentBranding(ctx, appID)
	filled, err := pdfdoc.Fill(tmpl, scalars, rows)
	if err == nil {
		var pdf []byte
		if pdf, err = pdfdoc.Render(filled, opt); err == nil {
			var uploadID string
			if uploadID, err = s.StageSDKDelivery(ctx, appID, filename, "application/pdf", bytes.NewReader(pdf), id); err == nil {
				url, exp, _, err = s.SignedDeliveryURL(ctx, appID, uploadID, "attachment")
				return url, exp, filename, err
			}
			return "", time.Time{}, "", err
		}
	}
	if err == pdfdoc.ErrTooLarge {
		err = errf(413, "document exceeds size limits")
	}
	return "", time.Time{}, "", err
}

// documentBranding resolves the workspace accent, instance company name and
// instance logo. Missing or undecodable branding falls back to defaults.
func (s *Service) documentBranding(ctx context.Context, appID string) (pdfdoc.Options, map[string]string) {
	ib, _ := s.GetInstanceBranding(ctx)
	accent := ib.ResolvedPrimary(false)
	if a, err := s.FindApp(ctx, appID); err == nil {
		if wb, err := s.GetWorkspaceBranding(ctx, a.WorkspaceID); err == nil {
			accent = wb.ResolvedAccent(false)
		}
	}
	opt := pdfdoc.Options{Accent: accent}
	if allowedInstanceBrandingStorageKey(ib.LogoKey) {
		if raw, err := s.Store.Get(ctx, ib.LogoKey); err == nil {
			// Check dimensions before decoding so a huge image cannot exhaust memory.
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil && cfg.Width*cfg.Height <= 4<<20 {
				if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
					opt.Logo = img
				}
			}
		}
	}
	return opt, map[string]string{"brand.name": ib.DisplayCompany(), "brand.color": accent}
}

// DocumentInfo describes a declared document (the template is omitted).
type DocumentInfo struct {
	ID        string    `json:"id"`
	Query     string    `json:"query"`
	Filename  string    `json:"filename"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListDocuments returns the app's declared documents ordered by id.
func (s *Service) ListDocuments(ctx context.Context, appID string) ([]DocumentInfo, error) {
	rows, err := s.DB.Query(ctx, `select id, query_id, filename, updated_at from flutics.app_documents where app_id = $1 order by id`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DocumentInfo{}
	for rows.Next() {
		var d DocumentInfo
		if err := rows.Scan(&d.ID, &d.Query, &d.Filename, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
