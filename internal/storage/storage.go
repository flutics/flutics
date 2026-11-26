// Package storage stores immutable app bundles and assets. Three backends:
// the local filesystem (development, single node), S3-compatible object
// storage (AWS S3, Cloudflare R2, MinIO) and the Postgres database itself. The active backend is chosen from
// the environment and can be changed at runtime from Settings > Storage.
package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Storage is a minimal blob store.
type Storage interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	// Check verifies that the backend is reachable and writable.
	Check(ctx context.Context) error
	// Describe returns a short, secret-free description (e.g. "s3://bucket/prefix").
	Describe() string
}

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("not found")

// Kinds of storage backends.
const (
	KindLocal    = "local"
	KindS3       = "s3"
	KindPostgres = "postgres"
)

// Config selects and configures a backend. Secrets are plain here; callers
// persist them encrypted.
type Config struct {
	Kind     string   `json:"kind"`
	Path     string   `json:"path,omitempty"` // local: root directory for blobs
	S3       S3Config `json:"s3"`
	CellMode bool     `json:"-"`
}

// S3Config configures an S3-compatible bucket.
type S3Config struct {
	Bucket          string `json:"bucket"`
	Region          string `json:"region"`
	Endpoint        string `json:"endpoint,omitempty"` // R2/MinIO; empty for AWS
	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"secret_access_key,omitempty"`
	PathStyle       bool   `json:"path_style,omitempty"`
	Prefix          string `json:"prefix,omitempty"`
}

// Validate checks required fields.
func (c Config) Validate() error {
	switch c.Kind {
	case "", KindLocal:
		if strings.TrimSpace(c.Path) == "" {
			return errors.New("path is required for local storage")
		}
	case KindS3:
		if strings.TrimSpace(c.S3.Bucket) == "" {
			return errors.New("bucket is required")
		}
		if strings.TrimSpace(c.S3.Region) == "" {
			return errors.New("region is required (use auto for R2)")
		}
		if c.S3.Endpoint != "" && !strings.HasPrefix(c.S3.Endpoint, "https://") && !strings.HasPrefix(c.S3.Endpoint, "http://") {
			return errors.New("endpoint must be an http(s) URL")
		}
		if (c.S3.AccessKeyID == "") != (c.S3.SecretAccessKey == "") {
			return errors.New("set both access key id and secret access key, or neither to use the default AWS credential chain")
		}
	case KindPostgres:
	default:
		return fmt.Errorf("unknown storage kind %q (local, s3 or postgres)", c.Kind)
	}
	return nil
}

// Open builds a backend from a config.
func Open(c Config) (Storage, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	switch c.Kind {
	case KindS3:
		return NewS3(c.S3)
	case KindPostgres:
		return nil, errors.New("postgres storage needs the database pool (use OpenWith)")
	default:
		return &Local{Dir: c.Path}, nil
	}
}

// OpenWith builds a backend from a config; db backs the postgres kind.
func OpenWith(c Config, db *pgxpool.Pool) (Storage, error) {
	if c.Kind == KindPostgres {
		if db == nil {
			return nil, errors.New("postgres storage needs a database")
		}
		return &Postgres{DB: db, CellMode: c.CellMode}, nil
	}
	return Open(c)
}

// New keeps the original constructor used by tests: local under dataDir/bundles.
func New(kind, dataDir, bucket string) (Storage, error) {
	switch kind {
	case "", KindLocal:
		return &Local{Dir: filepath.Join(dataDir, "bundles")}, nil
	case KindS3:
		return Open(Config{Kind: KindS3, S3: S3Config{Bucket: bucket, Region: "us-east-1"}})
	}
	return nil, errors.New("unknown storage " + kind)
}

// Local stores blobs under a directory.
type Local struct{ Dir string }

func (l *Local) path(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	if strings.Contains(clean, "..") || clean == "/" {
		return "", errors.New("invalid key")
	}
	return filepath.Join(l.Dir, clean), nil
}

func (l *Local) Put(_ context.Context, key string, data []byte, _ string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (l *Local) Get(_ context.Context, key string) ([]byte, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return b, err
}

func (l *Local) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *Local) Check(ctx context.Context) error { return probe(ctx, l) }

func (l *Local) Describe() string { return "file://" + l.Dir }

// probe writes, reads back and deletes a small object.
func probe(ctx context.Context, s Storage) error {
	key := ".flutics-probe/" + randHex(8)
	want := []byte("flutics storage check")
	if err := s.Put(ctx, key, want, "text/plain"); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	got, err := s.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	if string(got) != string(want) {
		return errors.New("read back different bytes")
	}
	if err := s.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	return nil
}

// Dynamic is a Storage whose backend can be swapped at runtime. Reads that miss
// on the active backend fall back to the previous ones (e.g. bundles published
// to the local disk before switching to S3).
type Dynamic struct {
	mu       sync.RWMutex
	cur      Storage
	fallback []Storage
}

// NewDynamic wraps an initial backend.
func NewDynamic(s Storage) *Dynamic { return &Dynamic{cur: s} }

// Swap replaces the active backend; the old one stays as a read fallback.
func (d *Dynamic) Swap(s Storage) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cur != nil && d.cur.Describe() != s.Describe() {
		keep := []Storage{d.cur}
		for _, f := range d.fallback {
			if f.Describe() != s.Describe() && f.Describe() != d.cur.Describe() {
				keep = append(keep, f)
			}
		}
		d.fallback = keep
	}
	d.cur = s
}

// Current returns the active backend.
func (d *Dynamic) Current() Storage {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cur
}

func (d *Dynamic) Put(ctx context.Context, key string, data []byte, ct string) error {
	return d.Current().Put(ctx, key, data, ct)
}

func (d *Dynamic) Get(ctx context.Context, key string) ([]byte, error) {
	d.mu.RLock()
	cur, fb := d.cur, append([]Storage{}, d.fallback...)
	d.mu.RUnlock()
	b, err := cur.Get(ctx, key)
	if !errors.Is(err, ErrNotFound) {
		return b, err
	}
	for _, f := range fb {
		if b, ferr := f.Get(ctx, key); ferr == nil {
			return b, nil
		}
	}
	return nil, err
}

func (d *Dynamic) Delete(ctx context.Context, key string) error { return d.Current().Delete(ctx, key) }
func (d *Dynamic) Check(ctx context.Context) error              { return d.Current().Check(ctx) }
func (d *Dynamic) Describe() string                             { return d.Current().Describe() }
