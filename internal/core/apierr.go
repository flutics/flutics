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

// resolveDeleteMiss explains a delete that matched no rows. Authorization is the
// DELETE policy alone: a live row still present means RLS refused the delete.
// Archiving is counted as success only when this user holds the stamp on a row
// that matches the predicate (including a row just archived in this transaction).
// Any other archived row is reported like a nonexistent row.
func (s *Service) resolveDeleteMiss(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, whereSQL string, params []any, userID string) (bool, error) {
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	q := append(params, userID)
	userParam := len(params) + 1
	var live, archivedByUser bool
	err := s.withServerRole(ctx, tx, rt, func() error {
		return tx.QueryRow(ctx, fmt.Sprintf(`select count(*) filter (where deleted_at is null) > 0,
			count(*) filter (where deleted_at is not null and deleted_by = ($%d::text)::uuid) > 0 from %s where %s`,
			userParam, T, whereSQL), q...).Scan(&live, &archivedByUser)
	})
	if err != nil {
		return false, err
	}
	if live {
		return false, errForbiddenRLS(table)
	}
	if archivedByUser {
		return true, nil
	}
	return false, errNotFoundRow()
}

func (s *Service) refuseMissingRowID(ctx context.Context, tx pgx.Tx, rt *appRuntime, table, rowID string) error {
	return s.refuseZeroRows(ctx, tx, rt, table, "id = ($1::text)::uuid", []any{rowID})
}
