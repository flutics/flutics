package core

import (
	"context"

	"github.com/flutics/flutics/internal/org"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RequestOrg is the org bound to this request (middleware + pool RLS).
type RequestOrg struct {
	org.Org
}

type requestOrgKey struct{}

type orgURLInPathKey struct{}

// WithRequestOrg stores the resolved org for handlers and DB acquire.
func WithRequestOrg(ctx context.Context, o *RequestOrg) context.Context {
	ctx = org.WithContext(ctx, o.ID)
	return context.WithValue(ctx, requestOrgKey{}, o)
}

// WithOrgURLInPath marks that this request was routed via /orgs/{slug}/….
func WithOrgURLInPath(ctx context.Context) context.Context {
	return context.WithValue(ctx, orgURLInPathKey{}, true)
}

// OrgURLInPath reports whether SSO/SCIM URLs should use the /orgs/{slug} prefix.
func OrgURLInPath(ctx context.Context) bool {
	v, _ := ctx.Value(orgURLInPathKey{}).(bool)
	return v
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

// SetOrgLocal sets flutics.org_id for the current transaction (app runtime path).
func SetOrgLocal(ctx context.Context, tx pgx.Tx, id org.ID) error {
	_, err := tx.Exec(ctx, `select set_config('flutics.org_id', $1, true)`, id.String())
	return err
}

// OrgID returns the tenant org for this request. Cell mode requires an org on the context.
func (s *Service) OrgID(ctx context.Context) (org.ID, error) {
	if s.Cfg.Cell.Mode {
		id, ok := org.FromContext(ctx)
		if !ok || id == (org.ID{}) {
			return org.ID{}, errf(401, "missing org")
		}
		return id, nil
	}
	return org.FromContextOrDefault(ctx, false), nil
}

// LookupOrgBySlug loads an org by slug (no RLS on flutics.orgs).
func (s *Service) LookupOrgBySlug(ctx context.Context, slug org.Slug) (*org.Org, error) {
	o := &org.Org{}
	var id uuid.UUID
	var slugS, name, status string
	err := s.DB.QueryRow(ctx, `select id, slug, name, status, created_at from flutics.orgs where slug = $1`, string(slug)).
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
