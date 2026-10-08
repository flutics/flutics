package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3 stores blobs in an S3-compatible bucket under an optional prefix.
type S3 struct {
	cfg    S3Config
	client *s3.Client
}

// NewS3 builds an S3 client. Without static keys it uses the default AWS
// credential chain (environment, shared config, ECS task role, IMDS).
func NewS3(c S3Config) (*S3, error) {
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(c.Region)}
	if c.AccessKeyID != "" {
		opts = append(opts, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, "")))
	}
	opts = append(opts, awsconfig.WithHTTPClient(&http.Client{Timeout: 30 * time.Second}))
	ac, err := awsconfig.LoadDefaultConfig(context.Background(), opts...)
	if err != nil {
		return nil, err
	}
	cl := s3.NewFromConfig(ac, func(o *s3.Options) {
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(strings.TrimRight(c.Endpoint, "/"))
		}
		o.UsePathStyle = c.PathStyle
		// R2 and MinIO do not support every flexible checksum; only send them when required.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	c.Prefix = strings.Trim(c.Prefix, "/")
	return &S3{cfg: c, client: cl}, nil
}

func (s *S3) key(k string) (string, error) {
	k = strings.TrimLeft(k, "/")
	if k == "" || strings.Contains(k, "..") {
		return "", errors.New("invalid key")
	}
	if s.cfg.Prefix != "" {
		return s.cfg.Prefix + "/" + k, nil
	}
	return k, nil
}

func (s *S3) Put(ctx context.Context, key string, data []byte, contentType string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	in := &s3.PutObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k), Body: bytes.NewReader(data), ContentLength: aws.Int64(int64(len(data)))}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	if strings.HasSuffix(key, ".js") || strings.HasSuffix(key, ".css") {
		in.CacheControl = aws.String("public, max-age=31536000, immutable")
	}
	_, err = s.client.PutObject(ctx, in)
	return s3err(err)
}

func (s *S3) Get(ctx context.Context, key string) ([]byte, error) {
	k, err := s.key(key)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k)})
	if err != nil {
		return nil, s3err(err)
	}
	defer out.Body.Close()
	return io.ReadAll(io.LimitReader(out.Body, 64<<20))
}

func (s *S3) Delete(ctx context.Context, key string) error {
	k, err := s.key(key)
	if err != nil {
		return err
	}
	_, err = s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(s.cfg.Bucket), Key: aws.String(k)})
	return s3err(err)
}

// Check confirms the bucket exists and the credentials can write, read and delete.
func (s *S3) Check(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(s.cfg.Bucket)}); err != nil {
		return fmt.Errorf("bucket %s: %w", s.cfg.Bucket, s3err(err))
	}
	return probe(ctx, s)
}

func (s *S3) Describe() string {
	d := "s3://" + s.cfg.Bucket
	if s.cfg.Prefix != "" {
		d += "/" + s.cfg.Prefix
	}
	if s.cfg.Endpoint != "" {
		d += " @ " + s.cfg.Endpoint
	}
	return d
}

func s3err(err error) error {
	if err == nil {
		return nil
	}
	var nsk *types.NoSuchKey
	if errors.As(err, &nsk) {
		return ErrNotFound
	}
	var nf *types.NotFound
	if errors.As(err, &nf) {
		return ErrNotFound
	}
	var ae smithy.APIError
	if errors.As(err, &ae) {
		switch ae.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return ErrNotFound
		}
		msg := ae.ErrorMessage()
		if msg == "" {
			msg = ae.ErrorCode()
		}
		return fmt.Errorf("%s: %s", ae.ErrorCode(), msg)
	}
	return err
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
