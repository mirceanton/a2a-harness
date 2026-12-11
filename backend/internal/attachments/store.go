// Package attachments manages file uploads to S3-compatible storage and delivery to agents as
// A2A FileParts (presigned URL or inline bytes). Uploads are authenticated and owner-scoped.
package attachments

import (
	"context"
	"io"
	"time"
)

// Store abstracts the S3-compatible object store for attachment bytes.
type Store interface {
	// Put uploads an object and returns its key.
	Put(ctx context.Context, key string, contentType string, body io.Reader) error
	// Get opens an object for reading. The caller must close the returned ReadCloser.
	Get(ctx context.Context, key string) (io.ReadCloser, string, error)
	// Head checks whether an object exists; it returns an error when the object is not found.
	Head(ctx context.Context, key string) error
	// PresignGet returns a presigned GET URL valid for the given TTL.
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Remove deletes an object (used in tests).
	Remove(ctx context.Context, key string) error
}
