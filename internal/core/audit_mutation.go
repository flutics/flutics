package core

import (
	"context"

	"github.com/flutics/flutics/internal/manifest"
)

type actionCol struct {
	col string
	val any
}

// AuditActionMutation records a data change without argument values.
func (s *Service) AuditActionMutation(ctx context.Context, wsID, actorID, appID, appSlug, actionID, table, rowID string, columns []string, outcome string, httpStatus int, id *Identity) {
	meta := map[string]any{"table": table, "columns": columns}
	if rowID != "" {
		meta["row_id"] = rowID
	}
	if id != nil && id.Kind == "shared" {
		meta["identity_kind"] = "shared"
		if appID != "" {
			if sid := s.UserShareIDForApp(ctx, actorID, appID); sid != "" {
				meta["share_id"] = sid
			}
		}
	}
	target := appSlug + "." + actionID
	if outcome == "denied" || outcome == "error" {
		s.recordAudit(ctx, wsID, actorID, "", "action.mutation", target, outcome, httpStatus, meta)
		return
	}
	s.recordAudit(ctx, wsID, actorID, "", "action.mutation", target, "ok", httpStatus, meta)
}

func columnNamesFromSets(keys, sets []actionCol) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range sets {
		if !seen[x.col] {
			seen[x.col] = true
			out = append(out, x.col)
		}
	}
	for _, x := range keys {
		if x.col != "id" && !seen[x.col] {
			seen[x.col] = true
			out = append(out, x.col)
		}
	}
	return out
}

func rowIDFromResult(res *Result) string {
	if res == nil || len(res.Rows) == 0 {
		return ""
	}
	if id, ok := res.Rows[0]["id"]; ok {
		return fmtID(id)
	}
	return ""
}

func fmtID(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return ""
	}
}

func columnNamesFromMutation(mu *manifest.Mutation) []string {
	if mu == nil {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	add := func(name string) {
		if name != "" && name != "id" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	switch mu.Kind {
	case "insert":
		for k := range mu.Args {
			add(k)
		}
	case "update", "merge":
		for k := range mu.Set {
			add(k)
		}
	case "delete":
		for _, k := range mu.Key {
			add(k)
		}
	}
	return out
}
