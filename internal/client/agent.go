package client

import (
	"encoding/json"
	"net/url"

	"github.com/google/jsonschema-go/jsonschema"
)

// AgentAnnotations are the MCP hints attached to a generated tool.
type AgentAnnotations struct {
	ReadOnlyHint    bool  `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  bool  `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// AgentTool is one per-app tool from GET /agent/tools.
type AgentTool struct {
	Name          string             `json:"name"`
	Title         string             `json:"title"`
	FullName      string             `json:"full_name"`
	Description   string             `json:"description"`
	App           string             `json:"app"`
	AppName       string             `json:"app_name"`
	Kind          string             `json:"kind"`
	ActionKind    string             `json:"action_kind,omitempty"`
	ID            string             `json:"id"`
	InputSchema   *jsonschema.Schema `json:"input_schema"`
	OutputSchema  *jsonschema.Schema `json:"output_schema,omitempty"`
	Annotations   AgentAnnotations   `json:"annotations"`
	Confirm       bool               `json:"confirm,omitempty"`
	RequiresGroup string             `json:"requires_group,omitempty"`
}

// AgentAppSummary is one app's exposed query/action counts.
type AgentAppSummary struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Owner       string `json:"owner,omitempty"`
	Queries     int    `json:"queries"`
	Actions     int    `json:"actions"`
}

// AgentToolList is the GET /agent/tools response.
type AgentToolList struct {
	Workspace string            `json:"workspace"`
	Mode      string            `json:"mode"`
	Tools     []AgentTool       `json:"tools"`
	Apps      []AgentAppSummary `json:"apps"`
	Settings  map[string]any    `json:"settings"`
}

// AgentTools fetches the caller's per-app tools for a workspace.
func (c *Client) AgentTools(w, mode string) (*AgentToolList, error) {
	p := ws(w) + "/agent/tools"
	if mode != "" {
		p += "?tools=" + url.QueryEscape(mode)
	}
	var out AgentToolList
	return &out, c.Do("GET", p, nil, &out)
}

// AgentCall runs an exposed query or action through the agent endpoint, which
// enforces manifest flags, admin switches and token scopes.
func (c *Client) AgentCall(w, app, kind, id string, args map[string]any, cursor string, confirmed bool) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	body := map[string]any{"app": app, "kind": kind, "id": id, "args": args}
	if cursor != "" {
		body["cursor"] = cursor
	}
	if confirmed {
		body["confirmed"] = true
	}
	var out map[string]any
	return out, c.Do("POST", ws(w)+"/agent/call", body, &out)
}

// APIErrorCode returns the machine-readable error code from an API error.
func APIErrorCode(err error) string {
	ae, ok := err.(*APIError)
	if !ok || ae.Body == nil {
		return ""
	}
	e, _ := ae.Body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// APIErrorDetail returns the detail object from an API error.
func APIErrorDetail(err error) map[string]any {
	ae, ok := err.(*APIError)
	if !ok || ae.Body == nil {
		return nil
	}
	d, _ := ae.Body["detail"].(map[string]any)
	return d
}

// JSONMap converts v to a generic map (used to flatten agent results).
func JSONMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	out := map[string]any{}
	json.Unmarshal(b, &out)
	return out
}

// AgentUpload stages a file for an agent-exposed action and returns {id}.
func (c *Client) AgentUpload(w, app, action, field, filename string, content []byte) (map[string]any, error) {
	var out map[string]any
	err := c.Do("POST", ws(w)+"/agent/upload", map[string]any{
		"app": app, "action": action, "field": field, "filename": filename, "content_base64": content,
	}, &out)
	return out, err
}

// Metrics calls the metrics app's reserved query ids: op is list, query or explain.
func (c *Client) Metrics(w, app, op string, args map[string]any) (map[string]any, error) {
	if args == nil {
		args = map[string]any{}
	}
	var out map[string]any
	return out, c.Do("POST", wApp(w)+"/"+url.PathEscape(app)+"/queries/metrics."+url.PathEscape(op)+"?agent=true", map[string]any{"args": args}, &out)
}
