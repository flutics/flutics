package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/flutics/flutics/internal/cluster"
	"github.com/flutics/flutics/internal/manifest"
)

// AgentApp is one app's live manifest plus the catalog fields agents see.
type AgentApp struct {
	Slug        string
	Name        string
	Description string
	Owner       string
	Manifest    *manifest.Manifest
}

// AgentApps returns every app and dataset in a workspace with its current
// manifest. The caller filters them for the signed-in user.
func (s *Service) AgentApps(ctx context.Context, wsID string) ([]*AgentApp, error) {
	rows, err := s.DB.Query(ctx, `select a.slug, a.name, coalesce(a.description,''), coalesce(u.name,''), v.manifest
		from flutics.apps a
		join flutics.app_versions v on v.id = a.current_version_id
		left join flutics.users u on u.id = a.created_by
		where a.workspace_id = $1 order by a.slug`, wsID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*AgentApp{}
	for rows.Next() {
		a := &AgentApp{}
		var mj []byte
		if err := rows.Scan(&a.Slug, &a.Name, &a.Description, &a.Owner, &mj); err != nil {
			return nil, err
		}
		if a.Manifest, err = manifest.FromJSON(mj); err != nil {
			continue
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AgentSettings are the workspace admin switches for agent access.
type AgentSettings struct {
	Enabled            bool            `json:"enabled"`
	Writes             bool            `json:"writes"`
	ConfirmDestructive bool            `json:"confirm_destructive"`
	Apps               map[string]bool `json:"apps,omitempty"`
	BudgetPerHour      int             `json:"budget_per_hour,omitempty"`
}

// DefaultAgentSettings returns the defaults when nothing is stored.
func DefaultAgentSettings() AgentSettings {
	return AgentSettings{Enabled: true, Writes: true, Apps: map[string]bool{}, BudgetPerHour: 600}
}

// GetAgentSettings reads the workspace switches (defaults when unset).
func (s *Service) GetAgentSettings(ctx context.Context, wsID string) (AgentSettings, error) {
	out := DefaultAgentSettings()
	var raw []byte
	if err := s.DB.QueryRow(ctx, `select agent_settings from flutics.workspaces where id = $1`, wsID).Scan(&raw); err != nil {
		return out, err
	}
	if len(raw) > 0 && string(raw) != "{}" {
		if err := json.Unmarshal(raw, &out); err != nil {
			return DefaultAgentSettings(), err
		}
	}
	if out.Apps == nil {
		out.Apps = map[string]bool{}
	}
	if out.BudgetPerHour <= 0 {
		out.BudgetPerHour = 600
	}
	return out, nil
}

// SetAgentSettings stores the workspace switches (admins only).
func (s *Service) SetAgentSettings(ctx context.Context, wsID string, in AgentSettings) error {
	if in.BudgetPerHour <= 0 {
		in.BudgetPerHour = 600
	}
	if in.BudgetPerHour > 100000 {
		in.BudgetPerHour = 100000
	}
	if in.Apps == nil {
		in.Apps = map[string]bool{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `update flutics.workspaces set agent_settings = $2 where id = $1`, wsID, b)
	if err == nil {
		cluster.Notify(ctx, s.DB, cluster.ChanApps, wsID)
	}
	return err
}

// AgentQueryOptions control paging for an agent query call. Zero values keep
// the shell behaviour (no wrapping).
type AgentQueryOptions struct {
	PageSize int
	Offset   int
}

// Agent scopes for PATs and OAuth grants.
const (
	AgentReadScope  = "agent:read"
	AgentWriteScope = "agent:write"
	agentAppPrefix  = "agent:app:"
)

var agentAppScopeRe = regexp.MustCompile(`^agent:app:[a-z][a-z0-9-]{1,48}[a-z0-9]$`)

// ValidAgentScope reports whether s is an agent scope accepted on a token.
func ValidAgentScope(s string) bool {
	return s == AgentReadScope || s == AgentWriteScope || agentAppScopeRe.MatchString(s)
}

const agentCursorVersion = 1

type agentCursor struct {
	V      int    `json:"v"`
	App    string `json:"app"`
	Query  string `json:"query"`
	Args   string `json:"args"`
	Offset int    `json:"offset"`
}

func argsHash(args map[string]any) string {
	b, _ := json.Marshal(args)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (s *Service) cursorMAC(payload string) string {
	m := hmac.New(sha256.New, []byte(s.Cfg.Secret))
	m.Write([]byte(payload))
	return hex.EncodeToString(m.Sum(nil))
}

// AgentCursor creates an opaque, signed continuation cursor.
func (s *Service) AgentCursor(appID, queryID string, args map[string]any, offset int) string {
	c := agentCursor{V: agentCursorVersion, App: appID, Query: queryID, Args: argsHash(args), Offset: offset}
	b, _ := json.Marshal(c)
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + s.cursorMAC(payload)
}

// AgentCursorOffset verifies a cursor for this app, query and arguments.
func (s *Service) AgentCursorOffset(cursor, appID, queryID string, args map[string]any) (int, error) {
	parts := strings.Split(cursor, ".")
	if len(parts) != 2 {
		return 0, errf(400, "invalid cursor")
	}
	if !hmac.Equal([]byte(s.cursorMAC(parts[0])), []byte(parts[1])) {
		return 0, errf(400, "invalid cursor")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return 0, errf(400, "invalid cursor")
	}
	var c agentCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.V != agentCursorVersion {
		return 0, errf(400, "invalid cursor")
	}
	if c.App != appID || c.Query != queryID || c.Args != argsHash(args) {
		return 0, errf(400, "cursor does not match this query and arguments")
	}
	if c.Offset < 0 {
		return 0, errf(400, "invalid cursor")
	}
	return c.Offset, nil
}

// agentPageSQL wraps a declared query for stable paging. SQL is still the
// stored, validated query; the wrapper only adds LIMIT/OFFSET parameters. The
// newlines keep a trailing `-- comment` from swallowing the closing
// parenthesis and the LIMIT clause.
func agentPageSQL(sql string, params int, pageSize, offset int) (string, []int) {
	sql = strings.TrimRight(strings.TrimSpace(sql), ";")
	wrapped := fmt.Sprintf("select * from (\n%s\n) q limit ($%d::text)::bigint offset ($%d::text)::bigint", sql, params+1, params+2)
	return wrapped, []int{pageSize + 1, offset}
}

func hasLimitArg(args map[string]*manifest.Arg) bool {
	return args["limit"] != nil || args["offset"] != nil
}

// AgentBudgetKey returns the limiter key used for a token's hourly budget.
func AgentBudgetKey(userID, tokenID string) string {
	if tokenID == "" {
		return "agent:user:" + userID
	}
	return "agent:token:" + tokenID
}

// AgentBudgetHint is the Retry-After value (seconds) for a token budget.
func AgentBudgetHint() string { return strconv.Itoa(3600) }
