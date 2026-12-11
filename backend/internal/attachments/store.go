// Package attachments manages file uploads to S3-compatible storage and delivery to agents as
// A2A FileParts (presigned URL or inline bytes). Uploads are authenticated and owner-scoped.
package attachments

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrObjectMissing reports an object removed or hidden by the store.
var ErrObjectMissing = errors.New("attachment object not found")

// Store abstracts the S3-compatible object store for attachment bytes.
type Store interface {
	// Put uploads an object of known size.
	Put(ctx context.Context, key string, contentType string, body io.Reader, size int64) error
	// Get opens an object for reading. The caller must close the returned ReadCloser.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Head checks whether an object exists. Missing objects return ErrObjectMissing.
	Head(ctx context.Context, key string) error
	// PresignGet returns a presigned GET URL valid for the given TTL.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Remove deletes an object (used to clean up failed uploads).
	Remove(ctx context.Context, key string) error
}
