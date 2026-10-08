// Package storage stores immutable app bundles. Local filesystem for development,
// S3 for production (CloudFront serves the bucket via OAC).
package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Storage is a minimal blob store for app bundles.
type Storage interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
}

// ErrNotFound is returned when a key does not exist.
var ErrNotFound = errors.New("not found")

// Local stores blobs under a directory.
type Local struct{ Dir string }

func (l *Local) path(key string) (string, error) {
	clean := filepath.Clean("/" + key)
	if strings.Contains(clean, "..") {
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

// S3 is the production implementation (bundles under s3://{bucket}/bundles/{app}/{version}/).
// Stub in the MVP: wire aws-sdk-go-v2 PutObject/GetObject here.
type S3 struct {
	Bucket string
	Prefix string
}

var errS3 = errors.New("s3 storage is not implemented in this build; set MEADOW_STORAGE=local")

func (s *S3) Put(context.Context, string, []byte, string) error { return errS3 }
func (s *S3) Get(context.Context, string) ([]byte, error)       { return nil, errS3 }

// New returns the configured storage backend.
func New(kind, dataDir, bucket string) (Storage, error) {
	switch kind {
	case "", "local":
		return &Local{Dir: filepath.Join(dataDir, "bundles")}, nil
	case "s3":
		return &S3{Bucket: bucket, Prefix: "bundles/"}, nil
	}
	return nil, errors.New("unknown storage " + kind)
}
