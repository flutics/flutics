package core

import (
	"context"
	"database/sql"

	"github.com/flutics/flutics/internal/org"
)

// Default org caps when flutics.org_quotas columns are null (0 = unlimited if set explicitly).
const (
	DefaultOrgMaxWorkspaces   int64 = 10
	DefaultOrgMaxApps         int64 = 50
	DefaultOrgMaxUsers        int64 = 50
	DefaultOrgMaxStorageBytes int64 = 10 << 30 // 10 GiB
)

type OrgQuotaLimits struct {
	Workspaces   int64 `json:"workspaces"`
	Apps         int64 `json:"apps"`
	Users        int64 `json:"users"`
	StorageBytes int64 `json:"storage_bytes"`
}

type OrgQuotaStatus struct {
	Limits OrgQuotaLimits `json:"limits"`
	Usage  OrgQuotaLimits `json:"usage"`
}

type OrgQuotaPatch struct {
	Workspaces   *int64 `json:"workspaces"`
	Apps         *int64 `json:"apps"`
	Users        *int64 `json:"users"`
	StorageBytes *int64 `json:"storage_bytes"`
}

type orgQuotaRow struct {
	workspaces, apps, users, storage sql.NullInt64
}

func effectiveOrgLimit(stored sql.NullInt64, def int64) int64 {
	if !stored.Valid {
		return def
	}
	return stored.Int64
}

// EnsureOrgQuotas inserts a quota row for an org when missing.
func (s *Service) EnsureOrgQuotas(ctx context.Context, orgID string) error {
	_, err := s.DB.Exec(ctx, `insert into flutics.org_quotas (org_id) values ($1) on conflict (org_id) do nothing`, orgID)
	return err
}

func (s *Service) loadOrgQuotaRow(ctx context.Context, orgID string) (orgQuotaRow, error) {
	var r orgQuotaRow
	err := s.DB.QueryRow(ctx, `select max_workspaces, max_apps, max_users, max_storage_bytes from flutics.org_quotas where org_id = $1`, orgID).
		Scan(&r.workspaces, &r.apps, &r.users, &r.storage)
	if noRows(err) {
		if err := s.EnsureOrgQuotas(ctx, orgID); err != nil {
			return r, err
		}
		err = s.DB.QueryRow(ctx, `select max_workspaces, max_apps, max_users, max_storage_bytes from flutics.org_quotas where org_id = $1`, orgID).
			Scan(&r.workspaces, &r.apps, &r.users, &r.storage)
	}
	return r, err
}

func (s *Service) OrgQuotaStatus(ctx context.Context, orgID string) (*OrgQuotaStatus, error) {
	row, err := s.loadOrgQuotaRow(ctx, orgID)
	if err != nil {
		return nil, err
	}
	oid, err := org.ParseID(orgID)
	if err != nil {
		return nil, err
	}
	octx := org.WithContext(ctx, oid)
	usage, err := s.orgQuotaUsage(octx, orgID)
	if err != nil {
		return nil, err
	}
	return &OrgQuotaStatus{
		Limits: OrgQuotaLimits{
			Workspaces:   effectiveOrgLimit(row.workspaces, DefaultOrgMaxWorkspaces),
			Apps:         effectiveOrgLimit(row.apps, DefaultOrgMaxApps),
			Users:        effectiveOrgLimit(row.users, DefaultOrgMaxUsers),
			StorageBytes: effectiveOrgLimit(row.storage, DefaultOrgMaxStorageBytes),
		},
		Usage: usage,
	}, nil
}

func (s *Service) PatchOrgQuotaLimits(ctx context.Context, orgID string, p OrgQuotaPatch) error {
	if err := s.EnsureOrgQuotas(ctx, orgID); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `
		update flutics.org_quotas set
			max_workspaces = case when $2::boolean then $3 else max_workspaces end,
			max_apps = case when $4::boolean then $5 else max_apps end,
			max_users = case when $6::boolean then $7 else max_users end,
			max_storage_bytes = case when $8::boolean then $9 else max_storage_bytes end
		where org_id = $1`,
		orgID,
		p.Workspaces != nil, nullableInt64(p.Workspaces),
		p.Apps != nil, nullableInt64(p.Apps),
		p.Users != nil, nullableInt64(p.Users),
		p.StorageBytes != nil, nullableInt64(p.StorageBytes),
	)
	return err
}

func nullableInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func (s *Service) orgQuotaUsage(ctx context.Context, orgID string) (OrgQuotaLimits, error) {
	var u OrgQuotaLimits
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.workspaces where org_id = $1`, orgID).Scan(&u.Workspaces); err != nil {
		return u, err
	}
	if err := s.DB.QueryRow(ctx, `
		select count(*) from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id
		where w.org_id = $1 and a.kind = 'app'`, orgID).Scan(&u.Apps); err != nil {
		return u, err
	}
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.org_members where org_id = $1`, orgID).Scan(&u.Users); err != nil {
		return u, err
	}
	if err := s.DB.QueryRow(ctx, `
		select coalesce(sum(uc.value), 0) from flutics.usage_counters uc
		join flutics.apps a on a.id::text = uc.scope_id and uc.scope = 'app' and uc.metric = $2 and uc.period = ''
		join flutics.workspaces w on w.id = a.workspace_id
		where w.org_id = $1`, orgID, QuotaStorageBytes).Scan(&u.StorageBytes); err != nil {
		return u, err
	}
	return u, nil
}

func (s *Service) enforceOrgWorkspacesQuota(ctx context.Context, orgID string) error {
	row, err := s.loadOrgQuotaRow(ctx, orgID)
	if err != nil {
		return err
	}
	limit := effectiveOrgLimit(row.workspaces, DefaultOrgMaxWorkspaces)
	if limit <= 0 {
		return nil
	}
	var n int64
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.workspaces where org_id = $1`, orgID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return codedErr(409, "quota_exceeded", "org workspace quota exceeded")
	}
	return nil
}

func (s *Service) enforceOrgAppsQuota(ctx context.Context, orgID string) error {
	row, err := s.loadOrgQuotaRow(ctx, orgID)
	if err != nil {
		return err
	}
	limit := effectiveOrgLimit(row.apps, DefaultOrgMaxApps)
	if limit <= 0 {
		return nil
	}
	var n int64
	if err := s.DB.QueryRow(ctx, `
		select count(*) from flutics.apps a
		join flutics.workspaces w on w.id = a.workspace_id
		where w.org_id = $1 and a.kind = 'app'`, orgID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return codedErr(409, "quota_exceeded", "org app quota exceeded")
	}
	return nil
}

func (s *Service) enforceOrgUsersQuota(ctx context.Context, orgID string) error {
	row, err := s.loadOrgQuotaRow(ctx, orgID)
	if err != nil {
		return err
	}
	limit := effectiveOrgLimit(row.users, DefaultOrgMaxUsers)
	if limit <= 0 {
		return nil
	}
	var n int64
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.org_members where org_id = $1`, orgID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return codedErr(409, "quota_exceeded", "org user quota exceeded")
	}
	return nil
}

func (s *Service) enforceOrgStorageQuota(ctx context.Context, orgID string, delta int64) error {
	if delta <= 0 {
		return nil
	}
	row, err := s.loadOrgQuotaRow(ctx, orgID)
	if err != nil {
		return err
	}
	limit := effectiveOrgLimit(row.storage, DefaultOrgMaxStorageBytes)
	if limit <= 0 {
		return nil
	}
	usage, err := s.orgQuotaUsage(ctx, orgID)
	if err != nil {
		return err
	}
	if usage.StorageBytes+delta > limit {
		return codedErr(409, "quota_exceeded", "org storage quota exceeded")
	}
	return nil
}

func (s *Service) orgMemberExists(ctx context.Context, orgID, userID string) bool {
	var ok bool
	_ = s.DB.QueryRow(ctx, `select exists(select 1 from flutics.org_members where org_id = $1 and user_id = $2)`, orgID, userID).Scan(&ok)
	return ok
}
