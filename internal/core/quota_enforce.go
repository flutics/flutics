package core

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

type rowCountEntry struct {
	n  int64
	at time.Time
}

// quotaUsageTotal reads cumulative usage (period "").
func (s *Service) quotaUsageTotal(ctx context.Context, scope, scopeID, metric string) (int64, error) {
	var n int64
	err := s.DB.QueryRow(ctx, `select value from flutics.usage_counters where scope = $1 and scope_id = $2 and metric = $3 and period = ''`,
		scope, scopeID, metric).Scan(&n)
	if noRows(err) {
		return 0, nil
	}
	return n, err
}

func (s *Service) addQuotaUsage(ctx context.Context, scope, scopeID, metric string, delta int64) error {
	if delta == 0 {
		return nil
	}
	_, err := s.DB.Exec(ctx, `
		insert into flutics.usage_counters(scope, scope_id, metric, period, value) values ($1,$2,$3,'',$4)
		on conflict (scope, scope_id, metric, period) do update set value = flutics.usage_counters.value + excluded.value`,
		scope, scopeID, metric, delta)
	return err
}

func (s *Service) enforceHardQuota(ctx context.Context, scope, scopeID string, sc QuotaScope, metric string, delta int64) error {
	limit := s.EffectiveQuotaLimit(ctx, sc, metric)
	if limit <= 0 {
		return s.addQuotaUsage(ctx, scope, scopeID, metric, delta)
	}
	used, err := s.quotaUsageTotal(ctx, scope, scopeID, metric)
	if err != nil {
		return err
	}
	if used+delta > limit {
		return codedErr(403, "quota_exceeded", "quota exceeded for %s", metric)
	}
	return s.addQuotaUsage(ctx, scope, scopeID, metric, delta)
}

func (s *Service) enforceWorkspaceUsersQuota(ctx context.Context, wsID string) error {
	limit := s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: wsID}, QuotaUsersPerWorkspace)
	if limit <= 0 {
		return nil
	}
	var n int64
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.workspace_members where workspace_id = $1`, wsID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return codedErr(403, "quota_exceeded", "quota exceeded for %s", QuotaUsersPerWorkspace)
	}
	return nil
}

func (s *Service) enforceWorkspaceAppsQuota(ctx context.Context, wsID string) error {
	limit := s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: wsID}, QuotaAppsPerWorkspace)
	if limit <= 0 {
		return nil
	}
	var n int64
	if err := s.DB.QueryRow(ctx, `select count(*) from flutics.apps where workspace_id = $1 and kind = 'app'`, wsID).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return codedErr(403, "quota_exceeded", "quota exceeded for %s", QuotaAppsPerWorkspace)
	}
	return nil
}

func (s *Service) enforceUploadQuotas(ctx context.Context, appID, wsID string, byteSize int) error {
	sc := QuotaScope{WorkspaceID: wsID, AppID: appID}
	var orgID string
	if err := s.DB.QueryRow(ctx, `select org_id::text from flutics.workspaces where id = $1`, wsID).Scan(&orgID); err != nil {
		return err
	}
	if err := s.enforceOrgStorageQuota(ctx, orgID, int64(byteSize)); err != nil {
		return err
	}
	if err := s.enforceHardQuota(ctx, "app", appID, sc, QuotaUploadCount, 1); err != nil {
		return err
	}
	return s.enforceHardQuota(ctx, "app", appID, sc, QuotaStorageBytes, int64(byteSize))
}

// EnforceMCPQuota applies the per-user daily MCP call quota.
func (s *Service) EnforceMCPQuota(ctx context.Context, userID string) error {
	return s.enforceMCPQuota(ctx, userID)
}

func (s *Service) enforceMCPQuota(ctx context.Context, userID string) error {
	sc := QuotaScope{UserID: userID}
	scopeID := userID
	if scopeID == "" {
		scopeID = "anonymous"
	}
	return s.ConsumeQuota(ctx, "user", scopeID, sc, QuotaMCPCallsPerDay, 1)
}

var rowCountCache sync.Map

func rowCountKey(appID, table string) string { return appID + "|" + table }

func (s *Service) cachedTableRows(ctx context.Context, rt *appRuntime, table string) (int64, error) {
	key := rowCountKey(rt.AppID, table)
	if v, ok := rowCountCache.Load(key); ok {
		e := v.(rowCountEntry)
		if time.Since(e.at) < 5*time.Minute {
			return e.n, nil
		}
	}
	T := manifest.QuoteIdent(rt.Schema) + "." + manifest.QuoteIdent(table)
	var n int64
	tx, err := s.ownerTx(ctx, rt)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, fmt.Sprintf("select count(*)::bigint from %s", T)).Scan(&n); err != nil {
		return 0, err
	}
	rowCountCache.Store(key, rowCountEntry{n: n, at: time.Now()})
	return n, nil
}

func (s *Service) bumpCachedTableRows(appID, table string, delta int64) {
	key := rowCountKey(appID, table)
	if v, ok := rowCountCache.Load(key); ok {
		e := v.(rowCountEntry)
		e.n += delta
		e.at = time.Now()
		rowCountCache.Store(key, e)
	}
}

func (s *Service) enforceRowsPerTable(ctx context.Context, rt *appRuntime, table string) error {
	limit := s.EffectiveQuotaLimit(ctx, QuotaScope{WorkspaceID: rt.WorkspaceID, AppID: rt.AppID}, QuotaRowsPerTable)
	if limit <= 0 {
		return nil
	}
	n, err := s.cachedTableRows(ctx, rt, table)
	if err != nil {
		return err
	}
	if n+1 > limit {
		return codedErr(403, "quota_exceeded", "quota exceeded for %s", QuotaRowsPerTable)
	}
	return nil
}
