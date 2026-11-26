package cell

import (
	"encoding/json"
	"net/http"

	"github.com/flutics/flutics/internal/org"
)

func (a *Admin) getOrgAccessGrants(w http.ResponseWriter, r *http.Request) {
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
	ctx := org.WithContext(r.Context(), o.ID)
	rows, err := a.Svc.ListAccessGrants(ctx)
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"grants": rows})
}
