package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/flutics/meadow/internal/auth"
	"github.com/flutics/meadow/internal/events"
	"github.com/flutics/meadow/internal/storage"
)

// Instance settings keys.
const (
	SettingStorage = "storage"
	SettingEvents  = "events"
)

// secretPaths are write-only fields: stored sealed with the server key and
// never returned to clients.
var secretPaths = map[string][]string{
	SettingStorage: {"s3.access_key_id", "s3.secret_access_key"},
	SettingEvents:  {"redis.password", "sqs.access_key_id", "sqs.secret_access_key", "pubsub.credentials_json", "servicebus.connection_string"},
}

// hinted secrets show their last four characters (access key ids are not keys).
var hinted = map[string]bool{"s3.access_key_id": true, "sqs.access_key_id": true}

// SecretState describes a write-only field without revealing it.
type SecretState struct {
	Set  bool   `json:"set"`
	Hint string `json:"hint,omitempty"`
}

// SettingView is what the API returns for a setting.
type SettingView struct {
	Key       string                 `json:"key"`
	Config    map[string]any         `json:"config"`
	Secrets   map[string]SecretState `json:"secrets"`
	Source    string                 `json:"source"` // env | settings
	UpdatedAt *time.Time             `json:"updated_at,omitempty"`
	UpdatedBy string                 `json:"updated_by,omitempty"`
	Active    string                 `json:"active"`
	Extra     map[string]any         `json:"extra,omitempty"`
}

// SettingInput is a PUT/test body. Empty secret fields keep the stored value.
type SettingInput struct {
	Config       map[string]any `json:"config"`
	ClearSecrets []string       `json:"clear_secrets"`
}

func getPath(m map[string]any, path string) string {
	v := m
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, _ := v[p].(map[string]any)
		if next == nil {
			return ""
		}
		v = next
	}
	s, _ := v[parts[len(parts)-1]].(string)
	return s
}

func setPath(m map[string]any, path string, val any) {
	v := m
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, _ := v[p].(map[string]any)
		if next == nil {
			next = map[string]any{}
			v[p] = next
		}
		v = next
	}
	if val == nil {
		delete(v, parts[len(parts)-1])
	} else {
		v[parts[len(parts)-1]] = val
	}
}

func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	m := map[string]any{}
	json.Unmarshal(b, &m)
	return m
}

func fromMap(m map[string]any, v any) error {
	b, _ := json.Marshal(m)
	return json.Unmarshal(b, v)
}

// envStorage is the storage configuration from the environment.
func (s *Service) envStorage() storage.Config {
	c := s.Cfg
	path := c.StoragePath
	if path == "" {
		path = filepath.Join(c.DataDir, "bundles")
	}
	return storage.Config{Kind: orDefault(c.Storage, storage.KindLocal), Path: path, S3: storage.S3Config{Bucket: c.S3Bucket, Region: c.S3Region,
		Endpoint: c.S3Endpoint, AccessKeyID: c.S3AccessKeyID, SecretAccessKey: c.S3SecretKey, PathStyle: c.S3PathStyle, Prefix: c.S3Prefix}}
}

// envEvents is the queue configuration from the environment.
func (s *Service) envEvents() events.Config {
	c := s.Cfg
	ec := events.Config{Kind: orDefault(c.EventsQueue, events.KindInProcess),
		SQS: events.SQSConfig{QueueURL: c.SQSQueueURL, Region: c.SQSRegion, Endpoint: c.SQSEndpoint, AccessKeyID: c.SQSAccessKeyID, SecretAccessKey: c.SQSSecretKey}}
	if c.RedisURL != "" {
		if rc, err := events.ParseRedisURL(c.RedisURL); err == nil {
			ec.Redis = rc
		}
	}
	ec.Redis.Stream = orDefault(ec.Redis.Stream, c.RedisStream)
	return ec
}

func (s *Service) envSetting(key string) map[string]any {
	if key == SettingStorage {
		return toMap(s.envStorage())
	}
	return toMap(s.envEvents())
}

// loadSetting returns the effective config (secrets included) and its source.
func (s *Service) loadSetting(ctx context.Context, key string) (map[string]any, string, *time.Time, string, error) {
	var cfg map[string]any
	var enc []byte
	var at time.Time
	var by string
	err := s.DB.QueryRow(ctx, `select i.config, i.secrets_enc, i.updated_at, coalesce(u.name, '') from meadow.instance_settings i
		left join meadow.users u on u.id = i.updated_by where i.key = $1`, key).Scan(&cfg, &enc, &at, &by)
	if noRows(err) {
		return s.envSetting(key), "env", nil, "", nil
	}
	if err != nil {
		return nil, "", nil, "", err
	}
	if len(enc) > 0 {
		plain, err := auth.Decrypt(s.Cfg.Secret, enc)
		if err != nil {
			return nil, "", nil, "", errf(500, "stored %s secrets cannot be decrypted (MEADOW_SECRET changed?)", key)
		}
		sec := map[string]string{}
		json.Unmarshal(plain, &sec)
		for p, v := range sec {
			setPath(cfg, p, v)
		}
	}
	return cfg, "settings", &at, by, nil
}

// StorageConfig returns the effective storage configuration.
func (s *Service) StorageConfig(ctx context.Context) (storage.Config, string, error) {
	m, src, _, _, err := s.loadSetting(ctx, SettingStorage)
	if err != nil {
		return storage.Config{}, "", err
	}
	var c storage.Config
	err = fromMap(m, &c)
	return c, src, err
}

// EventsConfig returns the effective queue configuration.
func (s *Service) EventsConfig(ctx context.Context) (events.Config, string, error) {
	m, src, _, _, err := s.loadSetting(ctx, SettingEvents)
	if err != nil {
		return events.Config{}, "", err
	}
	var c events.Config
	err = fromMap(m, &c)
	return c, src, err
}

func validKey(key string) error {
	if _, ok := secretPaths[key]; !ok {
		return ErrNotFound
	}
	return nil
}

// GetSetting returns a setting with secrets redacted.
func (s *Service) GetSetting(ctx context.Context, key string) (*SettingView, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	m, src, at, by, err := s.loadSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	v := &SettingView{Key: key, Config: m, Secrets: map[string]SecretState{}, Source: src, UpdatedAt: at, UpdatedBy: by}
	for _, p := range secretPaths[key] {
		val := getPath(m, p)
		st := SecretState{Set: val != ""}
		if hinted[p] && len(val) > 4 {
			st.Hint = "…" + val[len(val)-4:]
		}
		v.Secrets[p] = st
		setPath(m, p, nil)
	}
	switch key {
	case SettingStorage:
		if s.Store != nil {
			v.Active = s.Store.Describe()
		}
	case SettingEvents:
		if s.Bus != nil {
			v.Active = s.Bus.Queue().Kind()
			v.Extra = map[string]any{"consumers": s.Bus.Consumers()}
		}
	}
	return v, nil
}

// merge applies input onto the stored config, keeping secrets that were left empty.
func (s *Service) merge(ctx context.Context, key string, in SettingInput) (map[string]any, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	cur, _, _, _, err := s.loadSetting(ctx, key)
	if err != nil {
		return nil, err
	}
	next := toMap(in.Config)
	clear := map[string]bool{}
	for _, p := range in.ClearSecrets {
		clear[p] = true
	}
	for _, p := range secretPaths[key] {
		if clear[p] {
			setPath(next, p, nil)
		} else if getPath(next, p) == "" {
			if v := getPath(cur, p); v != "" {
				setPath(next, p, v)
			}
		}
	}
	return next, nil
}

// TestResult reports a connection test.
type TestResult struct {
	OK      bool    `json:"ok"`
	Error   string  `json:"error,omitempty"`
	Ms      float64 `json:"ms"`
	Backend string  `json:"backend"`
}

type checker interface {
	Check(context.Context) error
}

func (s *Service) open(key string, m map[string]any) (checker, string, func(), error) {
	switch key {
	case SettingStorage:
		var c storage.Config
		if err := fromMap(m, &c); err != nil {
			return nil, "", nil, errf(400, "invalid storage settings")
		}
		st, err := storage.Open(c)
		if err != nil {
			return nil, "", nil, errf(400, "%v", err)
		}
		return st, st.Describe(), func() {}, nil
	default:
		var c events.Config
		if err := fromMap(m, &c); err != nil {
			return nil, "", nil, errf(400, "invalid queue settings")
		}
		q, err := events.Open(c)
		if err != nil {
			return nil, "", nil, errf(400, "%v", err)
		}
		return q, q.Kind(), func() { q.Close() }, nil
	}
}

// TestSetting opens the configured backend and checks connectivity without saving.
func (s *Service) TestSetting(ctx context.Context, key string, in SettingInput) (*TestResult, error) {
	m, err := s.merge(ctx, key, in)
	if err != nil {
		return nil, err
	}
	c, desc, closeFn, err := s.open(key, m)
	if err != nil {
		return &TestResult{OK: false, Error: err.Error()}, nil
	}
	defer closeFn()
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t0 := time.Now()
	err = c.Check(cctx)
	res := &TestResult{OK: err == nil, Ms: float64(time.Since(t0).Microseconds()) / 1000, Backend: desc}
	if err != nil {
		res.Error = err.Error()
	}
	return res, nil
}

// SaveSetting validates, checks connectivity, stores (secrets sealed) and applies a setting.
func (s *Service) SaveSetting(ctx context.Context, key string, in SettingInput, userID string) (*SettingView, error) {
	m, err := s.merge(ctx, key, in)
	if err != nil {
		return nil, err
	}
	c, _, closeFn, err := s.open(key, m)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = c.Check(cctx)
	cancel()
	if err != nil {
		closeFn()
		return nil, errf(422, "connection check failed: %v", err)
	}
	sec := map[string]string{}
	for _, p := range secretPaths[key] {
		if v := getPath(m, p); v != "" {
			sec[p] = v
		}
		setPath(m, p, nil)
	}
	var enc []byte
	if len(sec) > 0 {
		b, _ := json.Marshal(sec)
		if enc, err = auth.Encrypt(s.Cfg.Secret, b); err != nil {
			closeFn()
			return nil, err
		}
	}
	if _, err := s.DB.Exec(ctx, `insert into meadow.instance_settings(key, config, secrets_enc, updated_by, updated_at) values ($1,$2,$3,$4,now())
		on conflict (key) do update set config = excluded.config, secrets_enc = excluded.secrets_enc, updated_by = excluded.updated_by, updated_at = now()`,
		key, m, enc, nullable(userID)); err != nil {
		closeFn()
		return nil, err
	}
	switch key {
	case SettingStorage:
		if d, ok := s.Store.(*storage.Dynamic); ok {
			d.Swap(c.(storage.Storage))
		}
	case SettingEvents:
		if s.Bus != nil {
			go s.Bus.Switch(context.Background(), c.(events.Queue))
		} else {
			closeFn()
		}
	default:
		closeFn()
	}
	s.Audit(ctx, "", userID, "", "settings.update", key, map[string]any{"kind": m["kind"]})
	return s.GetSetting(ctx, key)
}

// ResetSetting removes the stored setting so the environment applies again.
func (s *Service) ResetSetting(ctx context.Context, key string, userID string) (*SettingView, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(ctx, `delete from meadow.instance_settings where key = $1`, key); err != nil {
		return nil, err
	}
	if err := s.ApplySettings(ctx, key); err != nil {
		return nil, err
	}
	s.Audit(ctx, "", userID, "", "settings.reset", key, nil)
	return s.GetSetting(ctx, key)
}

// ApplySettings (re)builds the active backend for key from the effective config.
func (s *Service) ApplySettings(ctx context.Context, key string) error {
	switch key {
	case SettingStorage:
		c, _, err := s.StorageConfig(ctx)
		if err != nil {
			return err
		}
		st, err := storage.Open(c)
		if err != nil {
			return err
		}
		if d, ok := s.Store.(*storage.Dynamic); ok {
			d.Swap(st)
		}
	case SettingEvents:
		c, _, err := s.EventsConfig(ctx)
		if err != nil {
			return err
		}
		q, err := events.Open(c)
		if err != nil {
			return err
		}
		if s.Bus != nil {
			go s.Bus.Switch(context.Background(), q)
		}
	}
	return nil
}

// IsInstanceAdmin: instance settings belong to users who may create workspaces (Owners).
func (s *Service) IsInstanceAdmin(ctx context.Context, userID string) bool {
	return s.CanCreateWorkspace(ctx, userID)
}
