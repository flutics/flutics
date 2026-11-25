package cell

import (
	"encoding/json"
	"net/http"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

func (a *Admin) getOrgQuotas(w http.ResponseWriter, r *http.Request) {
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
	st, err := a.Svc.OrgQuotaStatus(a.sys(r.Context()), o.ID.String())
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

func (a *Admin) putOrgQuotas(w http.ResponseWriter, r *http.Request) {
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
	var patch core.OrgQuotaPatch
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&patch); err != nil {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	if patch.Workspaces != nil && *patch.Workspaces < 0 {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	if patch.Apps != nil && *patch.Apps < 0 {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	if patch.Users != nil && *patch.Users < 0 {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	if patch.StorageBytes != nil && *patch.StorageBytes < 0 {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	ctx := a.sys(r.Context())
	if err := a.Svc.PatchOrgQuotaLimits(ctx, o.ID.String(), patch); err != nil {
		http.Error(w, "error", 500)
		return
	}
	st, err := a.Svc.OrgQuotaStatus(ctx, o.ID.String())
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}
