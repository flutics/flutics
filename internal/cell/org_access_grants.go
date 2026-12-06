package cell

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/flutics/flutics/internal/org"
)

func (a *Admin) getOrgAccessGrants(w http.ResponseWriter, r *http.Request) {
	a.orgRead(w, r, "grants", func(ctx context.Context) (any, error) { return a.Svc.ListAccessGrants(ctx) })
}

func (a *Admin) getOrgGroups(w http.ResponseWriter, r *http.Request) {
	a.orgRead(w, r, "groups", func(ctx context.Context) (any, error) { return a.Svc.ListOrgGroups(ctx) })
}

func (a *Admin) getOrgRoles(w http.ResponseWriter, r *http.Request) {
	a.orgRead(w, r, "roles", func(ctx context.Context) (any, error) { return a.Svc.ListOrgRoles(ctx) })
}

func (a *Admin) getOrgEffectiveGrants(w http.ResponseWriter, r *http.Request) {
	a.orgRead(w, r, "grants", func(ctx context.Context) (any, error) { return a.Svc.ListEffectiveGrants(ctx) })
}

// orgRead authorizes the cell token, resolves {slug} and returns {key: list(ctx)} under that org.
func (a *Admin) orgRead(w http.ResponseWriter, r *http.Request, key string, list func(context.Context) (any, error)) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	o, err := a.Svc.LookupOrgBySlug(a.sys(r.Context()), slug)
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	rows, err := list(org.WithContext(r.Context(), o.ID))
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{key: rows})
}
