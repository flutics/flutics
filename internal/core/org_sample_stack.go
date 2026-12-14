package core

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const sampleStackLogMaxBytes = 64 << 10

const sampleStackStaleFailNote = "job marked failed: running longer than 1h (stale)"

// sampleStackRunningStaleAfter is how long a running job may block a new POST.
// ponytail: single-node shortcut; a proper lease/heartbeat would be more accurate.
const sampleStackRunningStaleAfter = time.Hour

// metaInboxWebhookSecretName is the workspace vault secret the control plane
// sets for the Meta/WhatsApp inbox verify token on the org Default workspace.
const metaInboxWebhookSecretName = "meta_webhook"

var (
	ErrSampleStackJobActive   = &Error{Status: 409, Code: "job_active", Msg: "job_active"}
	ErrSampleStackJobNotFound = &Error{Status: 404, Code: "not_found", Msg: "not found"}
)

// OrgSampleStackJob is the cell/API view of a sample-stack job row.
type OrgSampleStackJob struct {
	Status     string
	SkipInbox  bool
	Log        string
	StartedAt  *time.Time
	FinishedAt *time.Time
}

// OrgSampleStackPostInput is the control-plane POST body.
type OrgSampleStackPostInput struct {
	SkipInbox bool
}

// OrgSampleStackPatchInput updates job status and optionally appends log text.
type OrgSampleStackPatchInput struct {
	Status string
	Log    string // appended when non-empty
}

type sampleStackRowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func orgSampleStackForceSkipInbox(ctx context.Context, q sampleStackRowQuerier, orgID string) (bool, error) {
	var wsID string
	err := q.QueryRow(ctx, `select id::text from flutics.workspaces
		where org_id = $1 and slug = $2`, orgID, defaultWorkspaceSlug).Scan(&wsID)
	if noRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var hasSecret bool
	if err := q.QueryRow(ctx, `select exists(
			select 1 from flutics.secrets
			where scope = 'workspace' and workspace_id = $1::uuid and name = $2 and byte_len > 0)`,
		wsID, metaInboxWebhookSecretName).Scan(&hasSecret); err != nil {
		return false, err
	}
	if hasSecret {
		return true, nil
	}
	var hasMeta bool
	err = q.QueryRow(ctx, `select exists(
			select 1 from flutics.meta_accounts where org_id = $1 and workspace_id = $2::uuid)`,
		orgID, wsID).Scan(&hasMeta)
	return hasMeta, err
}

func scanOrgSampleStackJob(row pgx.Row) (OrgSampleStackJob, error) {
	var j OrgSampleStackJob
	err := row.Scan(&j.Status, &j.SkipInbox, &j.Log, &j.StartedAt, &j.FinishedAt)
	return j, err
}

func latestOrgSampleStackJobQ(ctx context.Context, q sampleStackRowQuerier, orgID string) (OrgSampleStackJob, error) {
	row := q.QueryRow(ctx, `select status, skip_inbox, log, started_at, finished_at
		from flutics.org_sample_stack_jobs
		where org_id = $1
		order by created_at desc, id desc
		limit 1`, orgID)
	j, err := scanOrgSampleStackJob(row)
	if noRows(err) {
		return OrgSampleStackJob{}, ErrSampleStackJobNotFound
	}
	return j, err
}

func (s *Service) latestOrgSampleStackJob(ctx context.Context, orgID string) (OrgSampleStackJob, error) {
	return latestOrgSampleStackJobQ(ctx, s.DB, orgID)
}

func failStaleOrgSampleStackJobTx(ctx context.Context, tx pgx.Tx, orgID string) error {
	now := time.Now().UTC()
	staleBefore := now.Add(-sampleStackRunningStaleAfter)
	var jobID, log string
	err := tx.QueryRow(ctx, `select id::text, log from flutics.org_sample_stack_jobs
		where org_id = $1 and status = 'running' and started_at is not null and started_at < $2
		order by created_at desc, id desc
		limit 1
		for update`, orgID, staleBefore).Scan(&jobID, &log)
	if noRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if log != "" {
		log += "\n"
	}
	log += sampleStackStaleFailNote
	log = trimSampleStackLog(log)
	_, err = tx.Exec(ctx, `update flutics.org_sample_stack_jobs set
			status = 'failed', finished_at = $2, log = $3
		where id = $1::uuid and status = 'running'`, jobID, now, log)
	return err
}

func trimSampleStackLog(log string) string {
	if len(log) <= sampleStackLogMaxBytes {
		return log
	}
	start := len(log) - sampleStackLogMaxBytes
	for start < len(log) && !utf8.RuneStart(log[start]) {
		start++
	}
	return log[start:]
}

func appendSampleStackLog(log, line string) string {
	if strings.TrimSpace(line) == "" {
		return log
	}
	if log != "" {
		log += "\n"
	}
	log += line
	return trimSampleStackLog(log)
}

// EnqueueOrgSampleStackJob creates a job or returns the active one unchanged.
func (s *Service) EnqueueOrgSampleStackJob(ctx context.Context, orgID string, in OrgSampleStackPostInput) (OrgSampleStackJob, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1::text, 0))`, "sample_stack:"+orgID); err != nil {
		return OrgSampleStackJob{}, err
	}
	if err := failStaleOrgSampleStackJobTx(ctx, tx, orgID); err != nil {
		return OrgSampleStackJob{}, err
	}
	j, err := latestOrgSampleStackJobQ(ctx, tx, orgID)
	if err != nil && !errors.Is(err, ErrSampleStackJobNotFound) {
		return OrgSampleStackJob{}, err
	}
	if err == nil {
		if j.Status == "queued" {
			if err := tx.Commit(ctx); err != nil {
				return OrgSampleStackJob{}, err
			}
			return j, nil
		}
		if j.Status == "running" && j.StartedAt != nil && time.Since(*j.StartedAt) < sampleStackRunningStaleAfter {
			if err := tx.Commit(ctx); err != nil {
				return OrgSampleStackJob{}, err
			}
			return j, nil
		}
	}
	forced, err := orgSampleStackForceSkipInbox(ctx, tx, orgID)
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	skip := in.SkipInbox || forced
	row := tx.QueryRow(ctx, `insert into flutics.org_sample_stack_jobs (org_id, status, skip_inbox)
		values ($1, 'queued', $2)
		returning status, skip_inbox, log, started_at, finished_at`, orgID, skip)
	j, err = scanOrgSampleStackJob(row)
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrgSampleStackJob{}, err
	}
	return j, nil
}

// GetOrgSampleStackJob returns the latest job for the org.
func (s *Service) GetOrgSampleStackJob(ctx context.Context, orgID string) (OrgSampleStackJob, error) {
	return s.latestOrgSampleStackJob(ctx, orgID)
}

// PatchOrgSampleStackJob applies a control-plane status transition.
func (s *Service) PatchOrgSampleStackJob(ctx context.Context, orgID string, in OrgSampleStackPatchInput) (OrgSampleStackJob, error) {
	status := strings.TrimSpace(in.Status)
	switch status {
	case "running", "done", "failed":
	default:
		return OrgSampleStackJob{}, errf(400, "invalid status")
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	defer tx.Rollback(ctx)
	var jobID string
	var curStatus string
	var log string
	var startedAt, finishedAt *time.Time
	err = tx.QueryRow(ctx, `select id::text, status, log, started_at, finished_at
		from flutics.org_sample_stack_jobs
		where org_id = $1
		order by created_at desc, id desc
		limit 1
		for update`, orgID).Scan(&jobID, &curStatus, &log, &startedAt, &finishedAt)
	if noRows(err) {
		return OrgSampleStackJob{}, ErrSampleStackJobNotFound
	}
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	ok := (curStatus == "queued" && status == "running") ||
		(curStatus == "running" && status == "running") ||
		(curStatus == "running" && (status == "done" || status == "failed"))
	if !ok {
		return OrgSampleStackJob{}, ErrSampleStackJobActive
	}
	log = appendSampleStackLog(log, in.Log)
	now := time.Now().UTC()
	newStarted := startedAt
	newFinished := finishedAt
	if status == "running" && curStatus == "queued" {
		newStarted = &now
	}
	if status == "done" || status == "failed" {
		newFinished = &now
	}
	row := tx.QueryRow(ctx, `update flutics.org_sample_stack_jobs set
			status = $2, log = $3, started_at = $4, finished_at = $5
		where id = $1::uuid and status = $6
		returning status, skip_inbox, log, started_at, finished_at`,
		jobID, status, log, newStarted, newFinished, curStatus)
	j, err := scanOrgSampleStackJob(row)
	if err != nil {
		return OrgSampleStackJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return OrgSampleStackJob{}, err
	}
	return j, nil
}

// FormatSampleStackJobUTC normalizes timestamps for JSON (RFC3339 UTC).
func FormatSampleStackJobUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
