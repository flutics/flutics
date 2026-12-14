// Package cell implements the cell-admin API and session handoff (contract v1).
package cell

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/flutics/flutics/internal/org"
)

type ErrorCode string

const (
	ErrUnauthorized  ErrorCode = "unauthorized"
	ErrNotFound      ErrorCode = "not_found"
	ErrInvalidSlug   ErrorCode = "invalid_slug"
	ErrConflict      ErrorCode = "conflict"
	ErrOrgSuspended  ErrorCode = "org_suspended"
	ErrQuotaExceeded ErrorCode = "quota_exceeded"
	ErrBadRequest    ErrorCode = "bad_request"
	ErrJobActive     ErrorCode = "job_active"
)

type ErrBody struct {
	Error ErrorCode `json:"error"`
}

type OrgJSON struct {
	ID        string    `json:"id"`
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func OrgToJSON(o org.Org) OrgJSON {
	return OrgJSON{
		ID: o.ID.String(), Slug: string(o.Slug), Name: o.Name,
		Status: string(o.Status), CreatedAt: o.CreatedAt.UTC(),
	}
}

type PutOrgBody struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type OrgList struct {
	Orgs []OrgJSON `json:"orgs"`
}

func writeErr(w http.ResponseWriter, status int, code ErrorCode) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrBody{Error: code})
}
