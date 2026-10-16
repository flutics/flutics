package core

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Postgres reports RLS violations with an empty TableName; the message names the table.
func TestMapPgErrRLSNamesTable(t *testing.T) {
	for _, c := range []struct {
		pe   *pgconn.PgError
		want string
	}{
		{&pgconn.PgError{Code: "42501", Message: `new row violates row-level security policy for table "settings"`}, "not permitted by row-level security on settings"},
		{&pgconn.PgError{Code: "42501", Message: `new row violates row-level security policy (USING expression) for table "settings"`}, "not permitted by row-level security on settings"},
		{&pgconn.PgError{Code: "42501", Message: "new row violates row-level security policy", TableName: "cards"}, "not permitted by row-level security on cards"},
		{&pgconn.PgError{Code: "42501", Message: "row-level security policy violation"}, "not permitted by row-level security"},
	} {
		var e *Error
		if !errors.As(mapPgErr(c.pe), &e) || e.Status != 403 || e.Msg != c.want {
			t.Fatalf("%q: got %v", c.pe.Message, mapPgErr(c.pe))
		}
	}
}

func TestMapPgErrLockTimeout(t *testing.T) {
	var e *Error
	err := mapPgErr(&pgconn.PgError{Code: "55P03", Message: "canceling statement due to lock timeout"})
	if !errors.As(err, &e) || e.Status != 409 {
		t.Fatalf("got %v", err)
	}
}
