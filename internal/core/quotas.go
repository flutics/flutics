package core

import (
	"context"
	"strings"
	"time"
)

const quotaLocalSuffix = "#local"

func quotaWorkspaceLocalID(workspaceID string) string { return workspaceID + quotaLocalSuffix }

func quotaAppLocalID(appID string) string { return appID + quotaLocalSuffix }

func quotaUserInWorkspaceID(workspaceID, userID string) string { return workspaceID + "|" + userID }

func quotaUserInWorkspacePrefix(workspaceID string) string { return workspaceID + "|" }

// Quota metrics (see flutics.quotas).
const (
	QuotaStorageBytes        = "storage_bytes"
	QuotaUploadCount         = "upload_count"
	QuotaRowsPerTable        = "rows_per_table"
	QuotaActionsPerMinute    = "actions_per_minute"
	QuotaDeliveriesPerMinute = "deliveries_per_minute"
	QuotaQueriesPerMinute    = "queries_per_minute"
	QuotaAppsPerWorkspace    = "apps_per_workspace"
	QuotaUsersPerWorkspace   = "users_per_workspace"
	QuotaMCPCallsPerDay      = "mcp_calls_per_day"
)

type QuotaScope struct {
	WorkspaceID string
	AppID       string
	UserID      string
}

func (s *Service) platformQuotaDefault(metric string) int64 {
	switch metric {
	case QuotaStorageBytes:
		return s.Cfg.QuotaStorageBytes
	case QuotaUploadCount:
		return s.Cfg.QuotaUploadCount
	case QuotaRowsPerTable:
		return s.Cfg.QuotaRowsPerTable
	case QuotaActionsPerMinute:
		return s.Cfg.QuotaActionsPerMinute
	case QuotaDeliveriesPerMinute:
		return s.Cfg.QuotaDeliveriesPerMinute
	case QuotaQueriesPerMinute:
		return s.Cfg.QuotaQueriesPerMinute
	case QuotaAppsPerWorkspace:
		return s.Cfg.QuotaAppsPerWorkspace
	case QuotaUsersPerWorkspace:
		return s.Cfg.QuotaUsersPerWorkspace
	case QuotaMCPCallsPerDay:
		return s.Cfg.QuotaMCPCallsPerDay
	default:
		return 0
	}
}

func (s *Service) dbQuotaLimit(ctx context.Context, scope, scopeID, metric string) (int64, bool) {
	var lim int64
	err := s.DB.QueryRow(ctx, `select limit_value from flutics.quotas where scope = $1 and scope_id = $2 and metric = $3`,
		scope, scopeID, metric).Scan(&lim)
	if err != nil {
		return 0, false
	}
	return lim, true
}

// EffectiveQuotaLimit returns the active cap (0 = unlimited).
func (s *Service) EffectiveQuotaLimit(ctx context.Context, sc QuotaScope, metric string) int64 {
	return s.effectiveQuotaLimit(ctx, sc, metric, "", "")
}

func (s *Service) effectiveQuotaLimit(ctx context.Context, sc QuotaScope, metric, skipScope, skipScopeID string) int64 {
	parent := s.platformQuotaDefault(metric)
	if v, ok := s.dbQuotaLimit(ctx, "platform", "", metric); ok && !quotaRowSkipped("platform", "", skipScope, skipScopeID) {
		parent = capQuota(parent, v)
	}
	if sc.WorkspaceID != "" {
		if v, ok := s.dbQuotaLimit(ctx, "workspace", sc.WorkspaceID, metric); ok && !quotaRowSkipped("workspace", sc.WorkspaceID, skipScope, skipScopeID) {
			parent = capQuota(parent, v)
		}
		if v, ok := s.dbQuotaLimit(ctx, "workspace", quotaWorkspaceLocalID(sc.WorkspaceID), metric); ok && !quotaRowSkipped("workspace", quotaWorkspaceLocalID(sc.WorkspaceID), skipScope, skipScopeID) {
			parent = capQuota(parent, v)
		}
	}
	if sc.AppID != "" {
		if v, ok := s.dbQuotaLimit(ctx, "app", sc.AppID, metric); ok && !quotaRowSkipped("app", sc.AppID, skipScope, skipScopeID) {
			parent = capQuota(parent, v)
		}
		if v, ok := s.dbQuotaLimit(ctx, "app", quotaAppLocalID(sc.AppID), metric); ok && !quotaRowSkipped("app", quotaAppLocalID(sc.AppID), skipScope, skipScopeID) {
			parent = capQuota(parent, v)
		}
	}
	if sc.UserID != "" {
		if sc.WorkspaceID != "" {
			wsUser := quotaUserInWorkspaceID(sc.WorkspaceID, sc.UserID)
			if v, ok := s.dbQuotaLimit(ctx, "user", wsUser, metric); ok && !quotaRowSkipped("user", wsUser, skipScope, skipScopeID) {
				parent = capQuota(parent, v)
			}
		}
		if v, ok := s.dbQuotaLimit(ctx, "user", sc.UserID, metric); ok && !quotaRowSkipped("user", sc.UserID, skipScope, skipScopeID) {
			parent = capQuota(parent, v)
		}
	}
	return parent
}

func quotaRowSkipped(scope, scopeID, skipScope, skipScopeID string) bool {
	return skipScope != "" && scope == skipScope && scopeID == skipScopeID
}

func capQuota(parent, child int64) int64 {
	if child <= 0 {
		return parent
	}
	if parent <= 0 {
		return child
	}
	if child < parent {
		return child
	}
	return parent
}

func quotaPeriod(metric string) string {
	now := time.Now().UTC()
	switch metric {
	case QuotaActionsPerMinute, QuotaDeliveriesPerMinute, QuotaQueriesPerMinute:
		return now.Format("2006-01-02T15:04")
	case QuotaMCPCallsPerDay:
		return now.Format("2006-01-02")
	default:
		return ""
	}
}

// QuotaUsage reads the persisted counter for a metric/period.
func (s *Service) QuotaUsage(ctx context.Context, scope, scopeID, metric string) (int64, error) {
	period := quotaPeriod(metric)
	var n int64
	err := s.DB.QueryRow(ctx, `select value from flutics.usage_counters where scope = $1 and scope_id = $2 and metric = $3 and period = $4`,
		scope, scopeID, metric, period).Scan(&n)
	if noRows(err) {
		return 0, nil
	}
	return n, err
}

// ConsumeQuota increments usage and returns an error when the limit is exceeded.
func (s *Service) ConsumeQuota(ctx context.Context, scope, scopeID string, sc QuotaScope, metric string, delta int64) error {
	limit := s.EffectiveQuotaLimit(ctx, sc, metric)
	if limit <= 0 {
		return nil
	}
	period := quotaPeriod(metric)
	var n int64
	err := s.DB.QueryRow(ctx, `
		insert into flutics.usage_counters(scope, scope_id, metric, period, value)
		values ($1,$2,$3,$4,$5)
		on conflict (scope, scope_id, metric, period) do update
		set value = flutics.usage_counters.value + excluded.value
		returning value`,
		scope, scopeID, metric, period, delta).Scan(&n)
	if err != nil {
		return err
	}
	if n > limit {
		switch metric {
		case QuotaActionsPerMinute, QuotaDeliveriesPerMinute, QuotaQueriesPerMinute, QuotaMCPCallsPerDay:
			return codedErr(429, "rate_limited", "quota exceeded for %s", metric)
		default:
			return codedErr(403, "quota_exceeded", "quota exceeded for %s", metric)
		}
	}
	return nil
}

// SetQuota stores an override (instance admin).
func (s *Service) SetQuota(ctx context.Context, scope, scopeID, metric string, limit int64) error {
	_, err := s.DB.Exec(ctx, `
		insert into flutics.quotas(scope, scope_id, metric, limit_value) values ($1,$2,$3,$4)
		on conflict (scope, scope_id, metric) do update set limit_value = excluded.limit_value`,
		scope, scopeID, metric, limit)
	return err
}

// SetWorkspaceQuota stores a workspace-admin override without touching instance-set rows.
func (s *Service) SetWorkspaceQuota(ctx context.Context, workspaceID string, scope, scopeID, metric string, limit int64) error {
	sc := QuotaScope{WorkspaceID: workspaceID}
	storeScope, storeID := scope, scopeID
	switch scope {
	case "workspace":
		storeScope, storeID = "workspace", quotaWorkspaceLocalID(workspaceID)
		sc.WorkspaceID = workspaceID
	case "app":
		storeScope, storeID = "app", quotaAppLocalID(scopeID)
		sc.AppID = scopeID
	case "user":
		storeScope, storeID = "user", quotaUserInWorkspaceID(workspaceID, scopeID)
		sc.UserID = scopeID
	default:
		return codedErr(400, "invalid_scope", "unsupported quota scope %s", scope)
	}
	ceiling := s.effectiveQuotaLimit(ctx, sc, metric, storeScope, storeID)
	if limit > 0 && ceiling > 0 && limit > ceiling {
		return codedErr(400, "quota_above_ceiling", "limit exceeds the maximum allowed (%d)", ceiling)
	}
	_, err := s.DB.Exec(ctx, `
		insert into flutics.quotas(scope, scope_id, metric, limit_value) values ($1,$2,$3,$4)
		on conflict (scope, scope_id, metric) do update set limit_value = excluded.limit_value`,
		storeScope, storeID, metric, limit)
	return err
}

// ListWorkspaceQuotas returns quota overrides visible to a workspace administrator.
func (s *Service) ListWorkspaceQuotas(ctx context.Context, workspaceID string, appIDs []string) ([]map[string]any, error) {
	ids := []string{workspaceID, quotaWorkspaceLocalID(workspaceID)}
	for _, id := range appIDs {
		ids = append(ids, id, quotaAppLocalID(id))
	}
	rows, err := s.DB.Query(ctx, `select scope, scope_id, metric, limit_value from flutics.quotas
		where scope_id = any($1::text[])
		   or scope_id like $2
		order by scope, scope_id, metric`,
		ids, quotaUserInWorkspacePrefix(workspaceID)+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanQuotaRows(rows)
}

// ListQuotas returns rows for a scope prefix.
func (s *Service) ListQuotas(ctx context.Context, scope, scopeID string) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `select scope, scope_id, metric, limit_value from flutics.quotas
		where ($1 = '' or scope = $1) and ($2 = '' or scope_id = $2) order by scope, scope_id, metric`,
		scope, scopeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanQuotaRows(rows)
}

func scanQuotaRows(rows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
}) ([]map[string]any, error) {
	out := []map[string]any{}
	for rows.Next() {
		var sc, sid, metric string
		var lim int64
		if err := rows.Scan(&sc, &sid, &metric, &lim); err != nil {
			return nil, err
		}
		if strings.HasSuffix(sid, quotaLocalSuffix) {
			sid = strings.TrimSuffix(sid, quotaLocalSuffix)
		} else if i := strings.Index(sid, "|"); i >= 0 {
			sid = sid[i+1:]
		}
		out = append(out, map[string]any{"scope": sc, "scope_id": sid, "metric": metric, "limit": lim})
	}
	return out, rows.Err()
}

// UsageSummary returns usage vs limit for admin dashboards.
func (s *Service) UsageSummary(ctx context.Context, scope, scopeID string, metric string, sc QuotaScope) (map[string]any, error) {
	var used int64
	var err error
	switch metric {
	case QuotaStorageBytes, QuotaUploadCount:
		used, err = s.quotaUsageTotal(ctx, scope, scopeID, metric)
	case QuotaAppsPerWorkspace:
		if scope == "workspace" && scopeID != "" {
			err = s.DB.QueryRow(ctx, `select count(*) from flutics.apps where workspace_id = $1 and kind = 'app'`, scopeID).Scan(&used)
		}
	case QuotaUsersPerWorkspace:
		if scope == "workspace" && scopeID != "" {
			err = s.DB.QueryRow(ctx, `select count(*) from flutics.workspace_members where workspace_id = $1`, scopeID).Scan(&used)
		}
	default:
		used, err = s.QuotaUsage(ctx, scope, scopeID, metric)
	}
	if err != nil {
		return nil, err
	}
	limit := s.EffectiveQuotaLimit(ctx, sc, metric)
	return map[string]any{"metric": metric, "used": used, "limit": limit}, nil
}

func (s *Service) enforceQueryQuota(ctx context.Context, rt *appRuntime, userID string) error {
	sc := QuotaScope{WorkspaceID: rt.WorkspaceID, AppID: rt.AppID, UserID: userID}
	return s.ConsumeQuota(ctx, "workspace", rt.WorkspaceID, sc, QuotaQueriesPerMinute, 1)
}

func (s *Service) enforceActionQuota(ctx context.Context, rt *appRuntime, userID string) error {
	sc := QuotaScope{WorkspaceID: rt.WorkspaceID, AppID: rt.AppID, UserID: userID}
	return s.ConsumeQuota(ctx, "workspace", rt.WorkspaceID, sc, QuotaActionsPerMinute, 1)
}

// overQuota reads usage without incrementing (for deferring deliveries without burning attempts).
func (s *Service) overQuota(ctx context.Context, scope, scopeID string, sc QuotaScope, metric string, delta int64) (bool, error) {
	limit := s.EffectiveQuotaLimit(ctx, sc, metric)
	if limit <= 0 {
		return false, nil
	}
	used, err := s.QuotaUsage(ctx, scope, scopeID, metric)
	if err != nil {
		return false, err
	}
	return used+delta > limit, nil
}
