package cell

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/opslog"
	"github.com/flutics/flutics/internal/org"
	"github.com/flutics/flutics/internal/rbac"
	"github.com/flutics/flutics/internal/version"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// Admin holds cell-admin deps.
type Admin struct {
	Svc          *core.Service
	TokenSHA256  []byte
	OperatorLogs *opslog.Store
	// Integrations handles events the control plane forwards, by provider name.
	Integrations map[string]IntegrationHandler
}

func (a *Admin) authorize(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return false
	}
	tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if tok == "" || len(a.TokenSHA256) != 32 {
		return false
	}
	sum := sha256Sum([]byte(tok))
	return subtle.ConstantTimeCompare(sum, a.TokenSHA256) == 1
}

// Mount registers /_cell/v1 admin routes when cell mode is on; 404 otherwise.
func (a *Admin) Mount(mux *http.ServeMux, cellMode bool) {
	if !cellMode {
		mux.HandleFunc("/_cell/v1/", notFound)
		return
	}
	mux.HandleFunc("GET /_cell/v1/health", a.health)
	mux.HandleFunc("GET /_cell/v1/orgs", a.listOrgs)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}", a.getOrg)
	mux.HandleFunc("PUT /_cell/v1/orgs/{slug}", a.putOrg)
	mux.HandleFunc("POST /_cell/v1/orgs/{slug}/suspend", a.suspendOrg)
	mux.HandleFunc("POST /_cell/v1/orgs/{slug}/resume", a.resumeOrg)
	mux.HandleFunc("POST /_cell/v1/orgs/{slug}/deprovision", a.deprovisionOrg)
	mux.HandleFunc("POST /_cell/v1/orgs/{slug}/rotate-dek", a.rotateOrgDEK)
	mux.HandleFunc("POST /_cell/v1/kek/rewrap", a.rewrapKEK)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/access-grants", a.getOrgAccessGrants)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/groups", a.getOrgGroups)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/roles", a.getOrgRoles)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/effective-grants", a.getOrgEffectiveGrants)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/quotas", a.getOrgQuotas)
	mux.HandleFunc("PUT /_cell/v1/orgs/{slug}/quotas", a.putOrgQuotas)
	mux.HandleFunc("PATCH /_cell/v1/orgs/{slug}/quotas", a.putOrgQuotas)
	mux.HandleFunc("POST /_cell/v1/orgs/{slug}/sample-stack", a.postOrgSampleStack)
	mux.HandleFunc("GET /_cell/v1/orgs/{slug}/sample-stack", a.getOrgSampleStack)
	mux.HandleFunc("PATCH /_cell/v1/orgs/{slug}/sample-stack", a.patchOrgSampleStack)
	mux.HandleFunc("PUT /_cell/v1/orgs/{slug}/directory-users", a.putDirectoryUser)
	mux.HandleFunc("GET /_cell/v1/meters", a.listMeters)
	mux.HandleFunc("GET /_cell/v1/session/handoff", a.handoffPage)
	mux.HandleFunc("POST /_cell/v1/session/handoff", a.handoffPost)
	mux.HandleFunc("GET /_cell/v1/operator/logs", a.listOperatorLogs)
	mux.HandleFunc("POST /_cell/v1/integrations/events", a.integrationEvents)
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeErr(w, 404, ErrNotFound)
}

func (a *Admin) sys(ctx context.Context) context.Context {
	return org.WithSystem(ctx)
}

func (a *Admin) health(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	var n int
	_ = a.Svc.DB.QueryRow(a.sys(r.Context()), `select count(*) from flutics.orgs`).Scan(&n)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"cell_id": a.Svc.Cfg.Cell.CellID,
		"version": versionString(),
		"orgs":    n,
	})
}

func (a *Admin) listOrgs(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	rows, err := a.Svc.DB.Query(a.sys(r.Context()), `select id, slug, name, status, created_at from flutics.orgs order by slug`)
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	defer rows.Close()
	out := OrgList{}
	for rows.Next() {
		var o org.Org
		var id uuid.UUID
		var slug, name, status string
		if err := rows.Scan(&id, &slug, &name, &status, &o.CreatedAt); err != nil {
			http.Error(w, "error", 500)
			return
		}
		o.ID = org.ID(id)
		o.Slug = org.Slug(slug)
		o.Name = name
		o.Status = org.Status(status)
		out.Orgs = append(out.Orgs, OrgToJSON(o))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (a *Admin) getOrg(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		code := ErrInvalidSlug
		if err == org.ErrReservedSlug {
			code = ErrInvalidSlug
		}
		writeErr(w, 404, code)
		return
	}
	o, err := a.Svc.LookupOrgBySlug(a.sys(r.Context()), slug)
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(OrgToJSON(*o))
}

func (a *Admin) putOrg(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	pathSlug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	var body PutOrgBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 100 {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	id, err := org.ParseID(body.ID)
	if err != nil {
		writeErr(w, 400, ErrInvalidSlug)
		return
	}
	ctx := org.WithContext(r.Context(), id)
	var existingID uuid.UUID
	err = a.Svc.DB.QueryRow(ctx, `select id from flutics.orgs where slug = $1`, string(pathSlug)).Scan(&existingID)
	if err == nil {
		if org.ID(existingID) != id {
			writeErr(w, 409, ErrConflict)
			return
		}
		_, _ = a.Svc.DB.Exec(ctx, `update flutics.orgs set name = $2 where id = $1`, id.String(), name)
	} else {
		_, err = a.Svc.DB.Exec(ctx, `insert into flutics.orgs (id, slug, name, status) values ($1,$2,$3,'active')`,
			id.String(), string(pathSlug), name)
		if err != nil {
			if isUnique(err) {
				writeErr(w, 409, ErrConflict)
				return
			}
			http.Error(w, "error", 500)
			return
		}
	}
	octx := org.WithContext(ctx, id)
	if err := rbac.EnsureBuiltins(octx, a.Svc.DB); err != nil {
		http.Error(w, "error", 500)
		return
	}
	if err := a.Svc.EnsureOrgDEK(octx, id); err != nil {
		http.Error(w, "error", 500)
		return
	}
	if err := a.Svc.EnsureDefaultWorkspace(octx, id, ""); err != nil {
		http.Error(w, "error", 500)
		return
	}
	if err := a.Svc.AttachDefaultWorkspaceAdmins(octx, id); err != nil {
		http.Error(w, "error", 500)
		return
	}
	if err := a.Svc.EnsureOrgQuotas(octx, id.String()); err != nil {
		http.Error(w, "error", 500)
		return
	}
	o, _ := a.Svc.LookupOrgBySlug(ctx, pathSlug)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(OrgToJSON(*o))
}

func (a *Admin) setOrgStatus(w http.ResponseWriter, r *http.Request, status org.Status) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	sys := a.sys(r.Context())
	tag, err := a.Svc.DB.Exec(sys, `update flutics.orgs set status = $2 where slug = $1`, string(slug), string(status))
	if err != nil || tag.RowsAffected() == 0 {
		writeErr(w, 404, ErrNotFound)
		return
	}
	o, _ := a.Svc.LookupOrgBySlug(sys, slug)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(OrgToJSON(*o))
}

func (a *Admin) suspendOrg(w http.ResponseWriter, r *http.Request) {
	a.setOrgStatus(w, r, org.StatusSuspended)
}

func (a *Admin) resumeOrg(w http.ResponseWriter, r *http.Request) {
	a.setOrgStatus(w, r, org.StatusActive)
}

func (a *Admin) deprovisionOrg(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	if err := a.Svc.DeprovisionOrgBySlug(a.sys(r.Context()), slug); err != nil {
		if coreErr, ok := core.AsError(err); ok && coreErr.Status == 409 {
			writeErr(w, 409, ErrConflict)
			return
		}
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Admin) rotateOrgDEK(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return
	}
	if err := a.Svc.RotateOrgDEK(a.sys(r.Context()), slug); err != nil {
		if coreErr, ok := core.AsError(err); ok && coreErr.Status >= 400 && coreErr.Status < 500 {
			writeErr(w, coreErr.Status, ErrNotFound)
			return
		}
		http.Error(w, "error", 500)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Admin) rewrapKEK(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	n, err := a.Svc.RewrapOrgDEKsWithKEK(a.sys(r.Context()))
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"rewrapped": n})
}

func isUnique(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23505"
}

func versionString() string { return version.Version }
