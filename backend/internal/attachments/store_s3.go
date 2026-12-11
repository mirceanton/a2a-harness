package attachments

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Config configures the S3-compatible store.
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	AccessKey string
	SecretKey string
	PathStyle bool // Use path-style addressing (bucket in path, not hostname)
}

// S3Store implements Store on any S3-compatible backend (AWS, MinIO, NAS).
type S3Store struct {
	client *minio.Client
	bucket string
}

// NewS3Store creates a SigV4 S3 store.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	endpoint := cfg.Endpoint
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, fmt.Errorf("HARNESS_S3_ENDPOINT must be an HTTP(S) origin")
	}
	opts := &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure:       u.Scheme == "https",
		Region:       cfg.Region,
		BucketLookup: minio.BucketLookupDNS,
	}
	if cfg.PathStyle {
		opts.BucketLookup = minio.BucketLookupPath
	}
	cl, err := minio.New(u.Host, opts)
	if err != nil {
		return nil, fmt.Errorf("attachments: create S3 client: %w", err)
	}
	return &S3Store{client: cl, bucket: cfg.Bucket}, nil
}

func (s *S3Store) Put(ctx context.Context, key string, contentType string, body io.Reader, size int64) error {
	_, err := s.client.PutObject(ctx, s.bucket, key, body, size, minio.PutObjectOptions{
		ContentType:          contentType,
		SendContentMd5:       true,
		DisableMultipart:     true,
		DisableContentSha256: true, // B2 doesn't support SigV4 streaming/chunk checksums.
	})
	if err != nil {
		return fmt.Errorf("attachments: put %q: %w", key, err)
	}
	return nil
}

func (s *S3Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, objectError(err)
	}
	// minio.GetObject is lazy. Read one byte to detect a failed GET before
	// committing a successful HTTP response, then replay that byte.
	var first [1]byte
	n, err := io.ReadFull(obj, first[:])
	if err != nil && err != io.EOF {
		_ = obj.Close()
		return nil, objectError(err)
	}
	return &objectBody{Reader: io.MultiReader(strings.NewReader(string(first[:n])), obj), Closer: obj}, nil
}

type objectBody struct {
	io.Reader
	io.Closer
}

func (s *S3Store) Head(ctx context.Context, key string) error {
	_, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	return objectError(err)
}

func objectError(err error) error {
	resp := minio.ToErrorResponse(err)
	if resp.Code == "NoSuchKey" || resp.StatusCode == 404 && resp.Code == "" {
		return ErrObjectMissing
	}
	return err
}

func (s *S3Store) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	u, err := s.client.PresignedGetObject(ctx, s.bucket, key, ttl, url.Values{})
	if err != nil {
		return "", fmt.Errorf("attachments: presign %q: %w", key, err)
	}
	return u.String(), nil
}

func (s *S3Store) Remove(ctx context.Context, key string) error {
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}
