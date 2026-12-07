package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/flutics/flutics/internal/manifest"
)

// metricsPrefix marks the reserved query ids "metrics.list", "metrics.query"
// and "metrics.explain". A declared query id cannot contain a dot, so they
// never collide, and they reuse the query routes, auth and rate limits.
const metricsPrefix = "metrics."

// runMetrics answers a metrics.* call for the metrics app appID. The compiled
// SQL runs through the same session as any query: the app's restricted role
// with the caller's identity, so RLS and the row and byte caps apply.
func (s *Service) runMetrics(ctx context.Context, appID, op string, args map[string]any, id *Identity) (*Result, error) {
	start := time.Now()
	if op != "list" && op != "query" && op != "explain" {
		return nil, errf(404, "unknown metrics operation %q", op)
	}
	// An external, anonymous or share-only caller never gets a number computed over rows
	// they may only partly see.
	if id.Kind != "" && id.Kind != "internal" {
		return nil, errf(403, "metrics are available to internal users only")
	}
	rt, err := s.runtimeFor(ctx, appID)
	if err != nil {
		return nil, err
	}
	if rt.M.Semantic == nil {
		return nil, errf(404, "%s declares no metrics", rt.Slug)
	}
	if IsAgentCall(ctx) && rt.M.AgentMode() == manifest.AgentNone {
		return nil, errf(403, "%s does not allow agent access (agent: none)", rt.Slug)
	}
	aud, err := s.audienceForApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	// Internal callers have no per-query allow-list to check (external and
	// anonymous callers were refused above), so only the audience applies.
	if err := s.CheckRuntimeAccess(ctx, appID, id.UserID, rt.M, aud, id, "", ""); err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "q:"+runtimeRateKey(ctx, id, appID, "metrics"), "120/min"); err != nil {
		return nil, err
	}
	if op == "list" {
		return &Result{Columns: []string{}, Rows: []map[string]any{}, Ms: ms(start),
			Metric: map[string]any{"metrics": rt.M.ListMetrics(id.Groups)}}, nil
	}
	var req manifest.MetricRequest
	if b, err := json.Marshal(args); err != nil {
		return nil, errf(400, "invalid arguments")
	} else if err := strictJSON(b, &req); err != nil {
		return nil, errf(400, "invalid arguments: %v", err)
	}
	plan, err := manifest.CompileMetrics(rt.M, req, id.Groups)
	if err != nil {
		return nil, errf(400, "%v", err)
	}
	s.addCostCoverage(ctx, rt, id, plan)
	if op == "explain" {
		return &Result{Columns: []string{}, Rows: []map[string]any{}, Ms: ms(start),
			Metric: map[string]any{"sql": plan.SQL, "params": plan.Params, "columns": plan.Columns, "limit": plan.Limit, "lineage": plan.Lineage}}, nil
	}
	if err := s.enforceQueryQuota(ctx, rt, id.UserID); err != nil {
		return nil, err
	}
	maxRows, maxBytes, timeout := s.effectiveQueryLimits(ctx, rt.WorkspaceID, nil)
	maxRows = min(maxRows, plan.Limit)
	tx, err := s.beginSession(ctx, rt, id, true, timeout)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, plan.SQL, plan.Params...)
	if err != nil {
		return nil, s.importErr(ctx, rt, err)
	}
	res, err := collect(rows, maxRows, maxBytes, false)
	if err != nil {
		return nil, s.importErr(ctx, rt, err)
	}
	plan.Lineage["as_of"] = time.Now().UTC().Format(time.RFC3339)
	plan.Lineage["truncated"] = res.Truncated
	res.Metric = map[string]any{"lineage": plan.Lineage}
	res.Ms = ms(start)
	return res, nil
}

func ms(start time.Time) float64 { return float64(time.Since(start).Microseconds()) / 1000 }

func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
