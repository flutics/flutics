package cell

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

type putDirectoryUserBody struct {
	Email     string `json:"email"`
	AccountID string `json:"account_id"`
	OrgRole   string `json:"org_role"`
}

// putDirectoryUser provisions cell directory user + org membership (same path as session handoff).
func (a *Admin) putDirectoryUser(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	var body putDirectoryUserBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	email := strings.TrimSpace(body.Email)
	accountID := strings.TrimSpace(body.AccountID)
	orgRole := strings.TrimSpace(body.OrgRole)
	if email == "" || accountID == "" {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	sys := a.sys(r.Context())
	o, err := a.Svc.LookupOrgBySlug(sys, slug)
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	tenantCtx := org.WithContext(r.Context(), o.ID)
	_, err = a.Svc.UpsertCellUser(tenantCtx, email, accountID, orgRole, o.ID)
	if err != nil {
		if coreErr, ok := core.AsError(err); ok {
			if coreErr.Code == "quota_exceeded" {
				writeErr(w, 409, ErrQuotaExceeded)
				return
			}
			if coreErr.Status >= 400 && coreErr.Status < 500 {
				writeErr(w, coreErr.Status, ErrInvalidSlug)
				return
			}
		}
		http.Error(w, "error", 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
