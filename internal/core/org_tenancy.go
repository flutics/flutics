package core

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/meadow-platform/meadow/internal/org"
)

// RequestOrg is the org bound to this request (middleware + pool RLS).
type RequestOrg struct {
	org.Org
}

type requestOrgKey struct{}

// WithRequestOrg stores the resolved org for handlers and DB acquire.
func WithRequestOrg(ctx context.Context, o *RequestOrg) context.Context {
	ctx = org.WithContext(ctx, o.ID)
	return context.WithValue(ctx, requestOrgKey{}, o)
}

// RequestOrgFrom returns the org attached by middleware, if any.
func RequestOrgFrom(ctx context.Context) (*RequestOrg, bool) {
	v := ctx.Value(requestOrgKey{})
	if v == nil {
		return nil, false
	}
	o, ok := v.(*RequestOrg)
	return o, ok
}

// SetOrgLocal sets meadow.org_id for the current transaction (app runtime path).
func SetOrgLocal(ctx context.Context, tx pgx.Tx, id org.ID) error {
	_, err := tx.Exec(ctx, `select set_config('meadow.org_id', $1, true)`, id.String())
	return err
}

// LookupOrgBySlug loads an org by slug (no RLS on meadow.orgs).
func (s *Service) LookupOrgBySlug(ctx context.Context, slug org.Slug) (*org.Org, error) {
	o := &org.Org{}
	var id uuid.UUID
	var slugS, name, status string
	err := s.DB.QueryRow(ctx, `select id, slug, name, status, created_at from meadow.orgs where slug = $1`, string(slug)).
		Scan(&id, &slugS, &name, &status, &o.CreatedAt)
	if err == nil {
		o.ID = org.ID(id)
		o.Slug = org.Slug(slugS)
		o.Name = name
		o.Status = org.Status(status)
	}
	if noRows(err) {
		return nil, ErrNotFound
	}
	return o, err
}
