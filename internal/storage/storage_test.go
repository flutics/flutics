package storage

import (
	"github.com/meadow-platform/meadow/internal/config"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func exercise(t *testing.T, s Storage) {
	t.Helper()
	ctx := context.Background()
	if err := s.Put(ctx, "app-1/1.0.0/app.js", []byte("console.log(1)"), "text/javascript"); err != nil {
		t.Fatal(err)
	}
	b, err := s.Get(ctx, "app-1/1.0.0/app.js")
	if err != nil || string(b) != "console.log(1)" {
		t.Fatalf("get: %q %v", b, err)
	}
	if _, err := s.Get(ctx, "missing/key"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.Delete(ctx, "app-1/1.0.0/app.js"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "app-1/1.0.0/app.js"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted key still readable: %v", err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestLocal(t *testing.T) {
	l := &Local{Dir: t.TempDir()}
	exercise(t, l)
	if err := l.Put(context.Background(), "../escape", []byte("x"), ""); err == nil {
		// filepath.Clean("/../escape") == "/escape": stays inside Dir, which is fine.
		if _, err := os.Stat(l.Dir + "/escape"); err != nil {
			t.Fatal("expected key to be confined to the storage dir")
		}
	}
}

func TestConfigValidate(t *testing.T) {
	cases := []struct {
		c  Config
		ok bool
	}{
		{Config{Kind: "local", Path: "/tmp/x"}, true},
		{Config{Kind: "local"}, false},
		{Config{Kind: "s3", S3: S3Config{Bucket: "b", Region: "us-east-1"}}, true},
		{Config{Kind: "s3", S3: S3Config{Region: "us-east-1"}}, false},
		{Config{Kind: "s3", S3: S3Config{Bucket: "b", Region: "auto", Endpoint: "ftp://x"}}, false},
		{Config{Kind: "s3", S3: S3Config{Bucket: "b", Region: "auto", AccessKeyID: "k"}}, false},
		{Config{Kind: "postgres"}, true},
		{Config{Kind: "gcs"}, false},
	}
	for i, c := range cases {
		if err := c.c.Validate(); (err == nil) != c.ok {
			t.Errorf("case %d: err=%v want ok=%v", i, err, c.ok)
		}
	}
}

// fakeS3 is a minimal path-style S3 endpoint (HeadBucket, Put/Get/Delete object)
// that also checks every request is SigV4-signed with the expected access key.
type fakeS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	types   map[string]string
	keyID   string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Authorization"), "Credential="+f.keyID+"/") {
		w.WriteHeader(403)
		io.WriteString(w, `<Error><Code>InvalidAccessKeyId</Code><Message>bad key</Message></Error>`)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if parts[0] != f.bucket {
		w.WriteHeader(404)
		io.WriteString(w, `<Error><Code>NoSuchBucket</Code><Message>no bucket</Message></Error>`)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(parts) == 1 || parts[1] == "" {
		w.WriteHeader(200) // HeadBucket
		return
	}
	key := parts[1]
	switch r.Method {
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.objects[key] = b
		f.types[key] = r.Header.Get("Content-Type")
		w.Header().Set("ETag", `"x"`)
	case http.MethodGet:
		b, ok := f.objects[key]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
			return
		}
		w.Write(b)
	case http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		w.WriteHeader(405)
	}
}

func TestS3Fake(t *testing.T) {
	f := &fakeS3{bucket: "bundles", objects: map[string][]byte{}, types: map[string]string{}, keyID: "AKIDTEST"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	s, err := Open(Config{Kind: "s3", S3: S3Config{Bucket: "bundles", Region: "us-east-1", Endpoint: srv.URL, PathStyle: true,
		AccessKeyID: "AKIDTEST", SecretAccessKey: "secret", Prefix: "/meadow/"}})
	if err != nil {
		t.Fatal(err)
	}
	exercise(t, s)
	s.Put(context.Background(), "a/b.js", []byte("x"), "text/javascript")
	if _, ok := f.objects["meadow/a/b.js"]; !ok {
		t.Fatalf("prefix not applied: %v", f.objects)
	}
	if f.types["meadow/a/b.js"] != "text/javascript" {
		t.Fatalf("content type not sent: %q", f.types["meadow/a/b.js"])
	}
	if !strings.Contains(s.Describe(), "s3://bundles/meadow") {
		t.Fatal(s.Describe())
	}
	bad, _ := Open(Config{Kind: "s3", S3: S3Config{Bucket: "bundles", Region: "us-east-1", Endpoint: srv.URL, PathStyle: true, AccessKeyID: "WRONG", SecretAccessKey: "x"}})
	if err := bad.Check(context.Background()); err == nil {
		t.Fatal("check with wrong key should fail")
	}
	other, _ := Open(Config{Kind: "s3", S3: S3Config{Bucket: "nope", Region: "us-east-1", Endpoint: srv.URL, PathStyle: true, AccessKeyID: "AKIDTEST", SecretAccessKey: "x"}})
	if err := other.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("missing bucket: %v", err)
	}
}

// TestS3MinIO runs against a real MinIO (or any S3 endpoint) when reachable:
// MEADOW_TEST_S3_ENDPOINT (default http://127.0.0.1:9000), keys minioadmin/minioadmin.
func TestS3MinIO(t *testing.T) {
	ep := config.Env("TEST_S3_ENDPOINT", "")
	if ep == "" {
		ep = "http://127.0.0.1:9000"
	}
	host := strings.TrimPrefix(strings.TrimPrefix(ep, "http://"), "https://")
	if c, err := net.DialTimeout("tcp", host, 500*time.Millisecond); err != nil {
		t.Skipf("no S3 endpoint at %s", ep)
	} else {
		c.Close()
	}
	key, secret := envOr("MEADOW_TEST_S3_ACCESS_KEY_ID", "minioadmin"), envOr("MEADOW_TEST_S3_SECRET_ACCESS_KEY", "minioadmin")
	cfg := S3Config{Bucket: "meadow-test", Region: "us-east-1", Endpoint: ep, PathStyle: true, AccessKeyID: key, SecretAccessKey: secret, Prefix: "t"}
	s, err := NewS3(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.client.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: aws.String(cfg.Bucket)})
	if err != nil && !strings.Contains(err.Error(), "BucketAlreadyOwnedByYou") && !strings.Contains(err.Error(), "BucketAlreadyExists") {
		t.Fatal(err)
	}
	exercise(t, s)
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func TestDynamicFallback(t *testing.T) {
	ctx := context.Background()
	a, b := &Local{Dir: t.TempDir()}, &Local{Dir: t.TempDir()}
	d := NewDynamic(a)
	d.Put(ctx, "old.js", []byte("old"), "")
	d.Swap(b)
	d.Put(ctx, "new.js", []byte("new"), "")
	if got, err := d.Get(ctx, "old.js"); err != nil || string(got) != "old" {
		t.Fatalf("fallback read: %q %v", got, err)
	}
	if _, err := a.Get(ctx, "new.js"); err == nil {
		t.Fatal("writes must go to the active backend")
	}
}
