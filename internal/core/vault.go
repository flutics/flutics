package core

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/meadow-platform/meadow/internal/manifest"
	"github.com/meadow-platform/meadow/internal/vault"
)

// SecretInfo is API-facing metadata for a vault secret.
type SecretInfo struct {
	Name        string         `json:"name"`
	Kind        string         `json:"kind"`
	Description string         `json:"description"`
	Version     int            `json:"version"`
	ByteLen     int            `json:"byte_len"`
	AppsMayUse  bool           `json:"apps_may_use,omitempty"`
	CreatedBy   string         `json:"created_by,omitempty"`
	UpdatedBy   string         `json:"updated_by,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	LastUsedAt  *time.Time     `json:"last_used_at,omitempty"`
	UsedBy      []SecretRefUse `json:"used_by,omitempty"`
}

type SecretRefUse struct {
	Kind string `json:"kind"` // app | email | connection
	Name string `json:"name"`
}

type SecretPutInput struct {
	Value       []byte
	Kind        string
	Description string
	AppsMayUse  *bool
}

// SecretPatchInput updates metadata only; nil pointer = omit field, non-nil description clears when "".
type SecretPatchInput struct {
	Kind        *string
	Description *string
	AppsMayUse  *bool
}

func (in SecretPatchInput) toMetaPatch(actorID string) (vault.MetaPatchInput, error) {
	if in.Kind != nil {
		if err := validateSecretKind(*in.Kind); err != nil {
			return vault.MetaPatchInput{}, err
		}
	}
	return vault.MetaPatchInput{
		Kind: in.Kind, Description: in.Description, AppsMayUse: in.AppsMayUse, ActorID: actorID,
	}, nil
}

var validSecretKinds = map[string]bool{
	"generic": true, "api_key": true, "password": true, "private_key": true,
	"oauth_client_secret": true, "webhook_signing": true, "token": true,
}

func validateSecretKind(kind string) error {
	if kind == "" {
		return nil
	}
	if !validSecretKinds[kind] {
		return errf(400, "kind must be one of generic, api_key, password, private_key, oauth_client_secret, webhook_signing, token")
	}
	return nil
}

func secretInUseErr(used []SecretRefUse) error {
	users := make([]string, len(used))
	for i, u := range used {
		users[i] = u.Kind + ":" + u.Name
	}
	e := errf(409, "secret is in use")
	e.Detail = map[string]any{"users": users}
	return e
}

var secretNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func metaToInfo(m vault.Meta, used []SecretRefUse) SecretInfo {
	return SecretInfo{
		Name: m.Name, Kind: m.Kind, Description: m.Description, Version: m.Version, ByteLen: m.ByteLen,
		AppsMayUse: m.AppsMayUse, CreatedBy: m.CreatedBy, UpdatedBy: m.UpdatedBy,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, LastUsedAt: m.LastUsedAt, UsedBy: used,
	}
}

func (s *Service) ListWorkspaceSecrets(ctx context.Context, wsID string) ([]SecretInfo, error) {
	if s.Vault == nil {
		return nil, errf(500, "vault not configured")
	}
	ms, err := s.Vault.List(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID})
	if err != nil {
		return nil, err
	}
	out := make([]SecretInfo, 0, len(ms))
	for _, m := range ms {
		used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, m.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, metaToInfo(m, used))
	}
	return out, nil
}

func (s *Service) ListInstanceSecrets(ctx context.Context) ([]SecretInfo, error) {
	ms, err := s.Vault.List(ctx, vault.Scope{Kind: "instance"})
	if err != nil {
		return nil, err
	}
	out := make([]SecretInfo, 0, len(ms))
	for _, m := range ms {
		used, err := s.secretUsers(ctx, vault.Scope{Kind: "instance"}, m.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, metaToInfo(m, used))
	}
	return out, nil
}

func (s *Service) PutWorkspaceSecret(ctx context.Context, wsID, name string, in SecretPutInput, actorID string) (SecretInfo, error) {
	if !secretNameRe.MatchString(name) {
		return SecretInfo{}, errf(400, "invalid secret name")
	}
	if err := validateSecretKind(in.Kind); err != nil {
		return SecretInfo{}, err
	}
	m, err := s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name, vault.PutInput{
		Kind: in.Kind, Description: in.Description, Value: in.Value, ActorID: actorID,
	})
	if err != nil {
		return SecretInfo{}, err
	}
	action := "secret.create"
	if m.Version > 1 {
		action = "secret.update"
	}
	s.Audit(ctx, wsID, actorID, "user", action, "secret:"+name, map[string]any{"scope": "workspace", "kind": m.Kind})
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name)
	if err != nil {
		return SecretInfo{}, err
	}
	return metaToInfo(m, used), nil
}

func (s *Service) PutInstanceSecret(ctx context.Context, name string, in SecretPutInput, actorID string) (SecretInfo, error) {
	if !secretNameRe.MatchString(name) {
		return SecretInfo{}, errf(400, "invalid secret name")
	}
	if err := validateSecretKind(in.Kind); err != nil {
		return SecretInfo{}, err
	}
	m, err := s.Vault.Put(ctx, vault.Scope{Kind: "instance"}, name, vault.PutInput{
		Kind: in.Kind, Description: in.Description, Value: in.Value, AppsMayUse: in.AppsMayUse, ActorID: actorID,
	})
	if err != nil {
		return SecretInfo{}, err
	}
	action := "secret.create"
	if m.Version > 1 {
		action = "secret.update"
	}
	s.Audit(ctx, "", actorID, "user", action, "secret:"+name, map[string]any{"scope": "instance", "kind": m.Kind})
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "instance"}, name)
	if err != nil {
		return SecretInfo{}, err
	}
	return metaToInfo(m, used), nil
}

func (s *Service) PatchWorkspaceSecret(ctx context.Context, wsID, name string, in SecretPatchInput, actorID string, viaInstanceAdmin bool) (SecretInfo, error) {
	if !secretNameRe.MatchString(name) {
		return SecretInfo{}, errf(400, "invalid secret name")
	}
	mp, err := in.toMetaPatch(actorID)
	if err != nil {
		return SecretInfo{}, err
	}
	m, err := s.Vault.UpdateMeta(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name, mp)
	if err != nil {
		if err == vault.ErrNotFound {
			return SecretInfo{}, ErrNotFound
		}
		if err == vault.ErrNoMetaUpdate {
			return SecretInfo{}, errf(400, "no metadata fields to update")
		}
		return SecretInfo{}, err
	}
	meta := map[string]any{"scope": "workspace", "kind": m.Kind}
	if viaInstanceAdmin {
		meta["via"] = "instance_admin"
	}
	s.Audit(ctx, wsID, actorID, "user", "secret.update", "secret:"+name, meta)
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name)
	if err != nil {
		return SecretInfo{}, err
	}
	return metaToInfo(m, used), nil
}

func (s *Service) PatchInstanceSecret(ctx context.Context, name string, in SecretPatchInput, actorID string) (SecretInfo, error) {
	if !secretNameRe.MatchString(name) {
		return SecretInfo{}, errf(400, "invalid secret name")
	}
	mp, err := in.toMetaPatch(actorID)
	if err != nil {
		return SecretInfo{}, err
	}
	m, err := s.Vault.UpdateMeta(ctx, vault.Scope{Kind: "instance"}, name, mp)
	if err != nil {
		if err == vault.ErrNotFound {
			return SecretInfo{}, ErrNotFound
		}
		if err == vault.ErrNoMetaUpdate {
			return SecretInfo{}, errf(400, "no metadata fields to update")
		}
		return SecretInfo{}, err
	}
	s.Audit(ctx, "", actorID, "user", "secret.update", "secret:"+name, map[string]any{"scope": "instance", "kind": m.Kind})
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "instance"}, name)
	if err != nil {
		return SecretInfo{}, err
	}
	return metaToInfo(m, used), nil
}

func (s *Service) PutWorkspaceSecretAsInstanceAdmin(ctx context.Context, wsID, name string, in SecretPutInput, actorID string) (SecretInfo, error) {
	if !secretNameRe.MatchString(name) {
		return SecretInfo{}, errf(400, "invalid secret name")
	}
	if err := validateSecretKind(in.Kind); err != nil {
		return SecretInfo{}, err
	}
	m, err := s.Vault.Put(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name, vault.PutInput{
		Kind: in.Kind, Description: in.Description, Value: in.Value, ActorID: actorID,
	})
	if err != nil {
		return SecretInfo{}, err
	}
	action := "secret.create"
	if m.Version > 1 {
		action = "secret.update"
	}
	s.Audit(ctx, wsID, actorID, "user", action, "secret:"+name, map[string]any{"scope": "workspace", "kind": m.Kind, "via": "instance_admin"})
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name)
	if err != nil {
		return SecretInfo{}, err
	}
	return metaToInfo(m, used), nil
}

func (s *Service) DeleteWorkspaceSecretAsInstanceAdmin(ctx context.Context, wsID, name, actorID string) error {
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name)
	if err != nil {
		return err
	}
	if len(used) > 0 {
		return secretInUseErr(used)
	}
	if err := s.Vault.Delete(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name); err != nil {
		if err == vault.ErrNotFound {
			return ErrNotFound
		}
		return err
	}
	s.Audit(ctx, wsID, actorID, "user", "secret.delete", "secret:"+name, map[string]any{"scope": "workspace", "via": "instance_admin"})
	return nil
}

func (s *Service) DeleteWorkspaceSecret(ctx context.Context, wsID, name, actorID string) error {
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name)
	if err != nil {
		return err
	}
	if len(used) > 0 {
		return secretInUseErr(used)
	}
	if err := s.Vault.Delete(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID}, name); err != nil {
		if err == vault.ErrNotFound {
			return ErrNotFound
		}
		return err
	}
	s.Audit(ctx, wsID, actorID, "user", "secret.delete", "secret:"+name, map[string]any{"scope": "workspace"})
	return nil
}

func (s *Service) DeleteInstanceSecret(ctx context.Context, name, actorID string) error {
	used, err := s.secretUsers(ctx, vault.Scope{Kind: "instance"}, name)
	if err != nil {
		return err
	}
	if len(used) > 0 {
		return secretInUseErr(used)
	}
	if err := s.Vault.Delete(ctx, vault.Scope{Kind: "instance"}, name); err != nil {
		if err == vault.ErrNotFound {
			return ErrNotFound
		}
		return err
	}
	s.Audit(ctx, "", actorID, "user", "secret.delete", "secret:"+name, map[string]any{"scope": "instance"})
	return nil
}

func (s *Service) secretUsers(ctx context.Context, scope vault.Scope, name string) ([]SecretRefUse, error) {
	var out []SecretRefUse
	// Published app manifests: the workspace's own apps, or every workspace's
	// apps for an instance secret, which a live app can resolve just the same.
	if scope.Kind == "workspace" || scope.Kind == "instance" {
		q := `select a.slug, v.manifest from meadow.apps a
			join meadow.app_versions v on v.id = a.current_version_id`
		var args []any
		if scope.Kind == "workspace" {
			q += ` where a.workspace_id = $1`
			args = append(args, scope.WorkspaceID)
		}
		q += ` order by a.slug`
		rows, err := s.DB.Query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var slug string
			var raw []byte
			if err := rows.Scan(&slug, &raw); err != nil {
				return nil, err
			}
			var m manifest.Manifest
			if err := json.Unmarshal(raw, &m); err != nil {
				// A manifest this build cannot read may still name the secret;
				// refusing to answer is safer than reporting "unused".
				return nil, err
			}
			for _, sr := range m.Secrets {
				if sr != nil && sr.Name == name {
					out = append(out, SecretRefUse{Kind: "app", Name: slug})
				}
			}
			if manifestUsesSecret(&m, name) {
				found := false
				for _, u := range out {
					if u.Kind == "app" && u.Name == slug {
						found = true
						break
					}
				}
				if !found {
					out = append(out, SecretRefUse{Kind: "app", Name: slug})
				}
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// instance email settings password_secret
	if scope.Kind == "instance" {
		var cfg []byte
		err := s.DB.QueryRow(ctx, `select config from meadow.instance_settings where key = 'email'`).Scan(&cfg)
		if err != nil && !noRows(err) {
			return nil, err
		}
		if emailSettingsUsesSecret(cfg, name) {
			out = append(out, SecretRefUse{Kind: "email", Name: "instance"})
		}
	}
	if scope.Kind == "workspace" {
		var smtp []byte
		err := s.DB.QueryRow(ctx, `select smtp from meadow.workspace_email_settings where workspace_id = $1`, scope.WorkspaceID).Scan(&smtp)
		if err != nil && !noRows(err) {
			return nil, err
		}
		if smtpJSONUsesSecret(smtp, name) {
			out = append(out, SecretRefUse{Kind: "email", Name: "workspace"})
		}
	}
	// Connection secrets (key-pair private key, OAuth client secret). A connection
	// can outlive the secret it points at, so deleting the secret while one
	// references it would break that connection silently at the next query.
	if scope.Kind == "instance" {
		rows, err := s.DB.Query(ctx, `select name from meadow.connections
			where private_key_secret = $1 or oauth_client_secret_secret = $1 order by name`, name)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var connName string
			if err := rows.Scan(&connName); err != nil {
				return nil, err
			}
			out = append(out, SecretRefUse{Kind: "connection", Name: connName})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func manifestUsesSecret(m *manifest.Manifest, name string) bool {
	for _, a := range m.Actions {
		for _, step := range a.AfterCommit {
			if step.Webhook != nil && usesSecretInWebhook(step.Webhook, name) {
				return true
			}
		}
	}
	return false
}

func usesSecretInWebhook(w *manifest.WebhookRequest, name string) bool {
	if w.Sign == name {
		return true
	}
	return strings.Contains(w.URL, "{{secret:"+name+"}}") || secretInMap(w.Headers, name) || secretInBody(w.Body, name)
}

func secretInMap(m map[string]string, name string) bool {
	for _, v := range m {
		if strings.Contains(v, "{{secret:"+name+"}}") {
			return true
		}
	}
	return false
}

func secretInBody(body any, name string) bool {
	b, _ := json.Marshal(body)
	return strings.Contains(string(b), "{{secret:"+name+"}}")
}

func emailSettingsUsesSecret(cfg []byte, name string) bool {
	var m map[string]any
	if json.Unmarshal(cfg, &m) != nil {
		return false
	}
	smtp, _ := m["smtp"].(map[string]any)
	if smtp == nil {
		return false
	}
	ps, _ := smtp["password_secret"].(string)
	return ps == name
}

func smtpJSONUsesSecret(raw []byte, name string) bool {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	ps, _ := m["password_secret"].(string)
	return ps == name
}

func (s *Service) checkSecrets(ctx context.Context, wsID string, m *manifest.Manifest) error {
	for _, sr := range m.Secrets {
		if sr == nil || sr.Name == "" {
			continue
		}
		if !secretNameRe.MatchString(sr.Name) {
			return errf(422, "secrets: invalid name %q", sr.Name)
		}
		if s.secretDeclaredExists(ctx, wsID, sr.Name) {
			continue
		}
		return errf(422, "secret %q is declared but not found in the workspace or instance vault (apps_may_use)", sr.Name)
	}
	return nil
}

func (s *Service) secretDeclaredExists(ctx context.Context, wsID, name string) bool {
	ms, err := s.Vault.List(ctx, vault.Scope{Kind: "workspace", WorkspaceID: wsID})
	if err == nil {
		for _, m := range ms {
			if m.Name == name {
				return true
			}
		}
	}
	ms, err = s.Vault.List(ctx, vault.Scope{Kind: "instance"})
	if err != nil {
		return false
	}
	for _, m := range ms {
		if m.Name == name && m.AppsMayUse {
			return true
		}
	}
	return false
}

func manifestSecretRefs(w *manifest.WebhookRequest) []string {
	var names []string
	collect := func(s string) {
		for _, m := range tmplRe.FindAllStringSubmatch(s, -1) {
			if name, ok := strings.CutPrefix(m[1], "secret:"); ok {
				names = append(names, name)
			}
		}
	}
	collect(w.URL)
	for _, v := range w.Headers {
		collect(v)
	}
	if w.Body != nil {
		b, _ := json.Marshal(w.Body)
		collect(string(b))
	}
	if w.Sign != "" {
		names = append(names, w.Sign)
	}
	return names
}

var (
	secretReadMu      sync.Mutex
	secretReadDedup   = map[string]time.Time{}
	secretReadSweptAt time.Time
)

// secretReadWindow is how long a repeated read of the same secret by the same
// consumer is not audited again.
const secretReadWindow = time.Minute

func (s *Service) auditSecretRead(ctx context.Context, wsID, scopeKind, secretName, consumer, appSlug string) {
	key := scopeKind + "|" + secretName + "|" + consumer + "|" + appSlug
	now := time.Now()
	secretReadMu.Lock()
	// Entries are only useful inside the window, so drop the expired ones at
	// most once per window instead of letting the map grow with app churn.
	if now.Sub(secretReadSweptAt) >= secretReadWindow {
		for k, t := range secretReadDedup {
			if now.Sub(t) >= secretReadWindow {
				delete(secretReadDedup, k)
			}
		}
		secretReadSweptAt = now
	}
	if t, ok := secretReadDedup[key]; ok && now.Sub(t) < secretReadWindow {
		secretReadMu.Unlock()
		return
	}
	secretReadDedup[key] = now
	secretReadMu.Unlock()
	s.Audit(ctx, wsID, "", "system", "secret.read", "secret:"+secretName,
		map[string]any{"consumer": consumer, "app": appSlug, "scope": scopeKind})
}

func (s *Service) resolveAppSecret(ctx context.Context, rt *appRuntime, name, consumer string) (string, error) {
	if !declaredSecret(rt.M, name) {
		return "", errf(500, "secret %q is not declared in the app manifest", name)
	}
	plain, meta, err := s.Vault.Get(ctx, vault.Scope{Kind: "workspace", WorkspaceID: rt.WorkspaceID}, name)
	if err == nil {
		s.auditSecretRead(ctx, rt.WorkspaceID, meta.Scope.Kind, name, consumer, rt.Slug)
		return string(plain), nil
	}
	if err != vault.ErrNotFound {
		return "", err
	}
	plain, meta, err = s.Vault.Get(ctx, vault.Scope{Kind: "instance"}, name)
	if err != nil {
		if err == vault.ErrNotFound {
			return "", errf(500, "secret %q is not configured", name)
		}
		return "", err
	}
	if !meta.AppsMayUse {
		return "", errf(500, "instance secret %q is not available to apps", name)
	}
	s.auditSecretRead(ctx, rt.WorkspaceID, meta.Scope.Kind, name, consumer, rt.Slug)
	return string(plain), nil
}

func (s *Service) resolvePlatformSecret(ctx context.Context, scope vault.Scope, name, consumer, wsID string) ([]byte, error) {
	plain, meta, err := s.Vault.Get(ctx, scope, name)
	if err != nil {
		return nil, err
	}
	s.auditSecretRead(ctx, wsID, meta.Scope.Kind, name, consumer, "")
	return plain, nil
}

func (s *Service) substituteSecretPlaceholders(ctx context.Context, rt *appRuntime, in string, consumer string) (string, error) {
	var rerr error
	out := tmplRe.ReplaceAllStringFunc(in, func(m string) string {
		k := tmplRe.FindStringSubmatch(m)[1]
		if name, ok := strings.CutPrefix(k, "secret:"); ok {
			v, err := s.resolveAppSecret(ctx, rt, name, consumer)
			if err != nil {
				rerr = err
				return ""
			}
			return v
		}
		return m
	})
	return out, rerr
}

func (s *Service) resolveWebhookSigningSecret(ctx context.Context, rt *appRuntime, signName string) (string, error) {
	if signName == "" {
		return "", nil
	}
	return s.resolveAppSecret(ctx, rt, signName, "webhook-sign")
}
