package cell

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/core"
	"github.com/flutics/flutics/internal/org"
)

type sampleStackJobJSON struct {
	Status     string     `json:"status"`
	SkipInbox  bool       `json:"skip_inbox"`
	Log        string     `json:"log"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

func sampleStackJobToJSON(j core.OrgSampleStackJob) sampleStackJobJSON {
	return sampleStackJobJSON{
		Status:     j.Status,
		SkipInbox:  j.SkipInbox,
		Log:        j.Log,
		StartedAt:  core.FormatSampleStackJobUTC(j.StartedAt),
		FinishedAt: core.FormatSampleStackJobUTC(j.FinishedAt),
	}
}

func (a *Admin) writeSampleStackJob(w http.ResponseWriter, j core.OrgSampleStackJob) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sampleStackJobToJSON(j))
}

func (a *Admin) orgSampleStackResolve(w http.ResponseWriter, r *http.Request) (org.ID, bool) {
	slug, err := org.ParseSlug(r.PathValue("slug"))
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return org.ID{}, false
	}
	o, err := a.Svc.LookupOrgBySlug(a.sys(r.Context()), slug)
	if err != nil {
		writeErr(w, 404, ErrNotFound)
		return org.ID{}, false
	}
	return o.ID, true
}

func (a *Admin) postOrgSampleStack(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	oid, ok := a.orgSampleStackResolve(w, r)
	if !ok {
		return
	}
	var body struct {
		SkipInbox bool `json:"skip_inbox"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, 400, ErrBadRequest)
		return
	}
	ctx := org.WithContext(a.sys(r.Context()), oid)
	j, err := a.Svc.EnqueueOrgSampleStackJob(ctx, oid.String(), core.OrgSampleStackPostInput{SkipInbox: body.SkipInbox})
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	a.writeSampleStackJob(w, j)
}

func (a *Admin) getOrgSampleStack(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	oid, ok := a.orgSampleStackResolve(w, r)
	if !ok {
		return
	}
	ctx := org.WithContext(a.sys(r.Context()), oid)
	j, err := a.Svc.GetOrgSampleStackJob(ctx, oid.String())
	if err != nil {
		if err == core.ErrSampleStackJobNotFound {
			writeErr(w, 404, ErrNotFound)
			return
		}
		http.Error(w, "error", 500)
		return
	}
	a.writeSampleStackJob(w, j)
}

func (a *Admin) patchOrgSampleStack(w http.ResponseWriter, r *http.Request) {
	if !a.authorize(r) {
		writeErr(w, 401, ErrUnauthorized)
		return
	}
	oid, ok := a.orgSampleStackResolve(w, r)
	if !ok {
		return
	}
	var body struct {
		Status string `json:"status"`
		Log    string `json:"log"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, 400, ErrBadRequest)
		return
	}
	ctx := org.WithContext(a.sys(r.Context()), oid)
	j, err := a.Svc.PatchOrgSampleStackJob(ctx, oid.String(), core.OrgSampleStackPatchInput{
		Status: strings.TrimSpace(body.Status),
		Log:    body.Log,
	})
	if err != nil {
		if coreErr, ok := core.AsError(err); ok {
			if coreErr.Code == "job_active" {
				writeErr(w, 409, ErrJobActive)
				return
			}
			if coreErr.Status == 400 {
				writeErr(w, 400, ErrBadRequest)
				return
			}
			if coreErr.Status == 404 {
				writeErr(w, 404, ErrNotFound)
				return
			}
		}
		http.Error(w, "error", 500)
		return
	}
	a.writeSampleStackJob(w, j)
}
