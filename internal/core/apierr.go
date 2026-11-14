package core

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/manifest"
)

func codeForStatus(status int) string {
	switch status {
	case 404:
		return "not_found"
	case 403:
		return "forbidden"
	case 409:
		return "conflict"
	case 408:
		return "query_timeout"
	case 413:
		return "result_too_large"
	case 422:
		return "unprocessable_entity"
	case 429:
		return "rate_limited"
	case 504:
		return "gateway_timeout"
	default:
		if status >= 500 {
			return "internal_error"
		}
		return "bad_request"
	}
}

func codedErr(status int, code, msg string, a ...any) *Error {
	m := fmt.Sprintf(msg, a...)
	if code == "" {
		code = codeForStatus(status)
	}
	return &Error{Status: status, Code: code, Msg: m}
}

// APIErrorBody is the standard JSON error envelope.
func APIErrorBody(e *Error) map[string]any {
	code := e.Code
	if code == "" {
		code = codeForStatus(e.Status)
	}
	body := map[string]any{
		"error": map[string]any{"code": code, "message": e.Msg},
	}
	if e.Detail != nil {
		body["detail"] = e.Detail
	}
	return body
}

func errNotFoundRow() error {
	return codedErr(404, "not_found", "no matching row")
}

func errForbiddenRLS(table string) error {
	if table == "" {
		return codedErr(403, "forbidden", "forbidden")
	}
	return codedErr(403, "forbidden", "not permitted by row-level security on %s", table)
}

func (s *Service) tableRowExists(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, whereSQL string, params []any) (bool, error) {
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	sql := fmt.Sprintf("select exists(select 1 from %s where %s)", T, whereSQL)
	var ok bool
	err := s.withServerRole(ctx, tx, rt, func() error {
		return tx.QueryRow(ctx, sql, params...).Scan(&ok)
	})
	return ok, err
}

func (s *Service) refuseZeroRows(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, whereSQL string, params []any) error {
	exists, err := s.tableRowExists(ctx, tx, rt, table, whereSQL, params)
	if err != nil {
		return err
	}
	if exists {
		return errForbiddenRLS(table)
	}
	return errNotFoundRow()
}

// resolveDeleteMiss explains a delete that matched no rows. A soft delete keeps
// the row and reports zero rows, so a live row means RLS refused the delete,
// while an archived row means it succeeded. It runs as the system role because
// the archive is hidden from the app.
func (s *Service) resolveDeleteMiss(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, whereSQL string, params []any) (bool, error) {
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	var live, archived bool
	err := s.withServerRole(ctx, tx, rt, func() error {
		return tx.QueryRow(ctx, fmt.Sprintf(`select count(*) filter (where deleted_at is null) > 0,
			count(*) filter (where deleted_at is not null) > 0 from %s where %s`, T, whereSQL), params...).Scan(&live, &archived)
	})
	if err != nil {
		return false, err
	}
	if live {
		return false, errForbiddenRLS(table)
	}
	if archived {
		return true, nil
	}
	return false, errNotFoundRow()
}

func (s *Service) refuseMissingRowID(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, rowID string) error {
	return s.refuseZeroRows(ctx, tx, rt, table, "id = ($1::text)::uuid", []any{rowID})
}
