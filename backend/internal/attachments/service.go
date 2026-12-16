// Package attachments stores owner-scoped chat files and resolves them for A2A delivery.
package attachments

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

type IdentityFunc func(ctx context.Context) (uuid.UUID, error)

type Config struct {
	Logger       *slog.Logger
	Queries      *db.Queries
	Store        Store
	Identity     IdentityFunc
	MaxSizeBytes int64
	InlineLimit  int64
	PresignTTL   time.Duration
}

type Service struct {
	cfg Config
	q   *db.Queries
}

func New(cfg Config) *Service {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.MaxSizeBytes <= 0 {
		cfg.MaxSizeBytes = 32 << 20
	}
	if cfg.InlineLimit <= 0 {
		cfg.InlineLimit = 1 << 20
	}
	if cfg.PresignTTL <= 0 {
		cfg.PresignTTL = 15 * time.Minute
	}
	return &Service{cfg: cfg, q: cfg.Queries}
}

var errUnavailable = errors.New("attachments are unavailable")

// ObjectStore exposes the configured object store so sibling modules (renders) reuse the same bucket
// and presign machinery. Nil when attachments are off.
func (s *Service) ObjectStore() Store { return s.cfg.Store }

// PresignTTL exposes the configured presigned-URL lifetime.
func (s *Service) PresignTTL() time.Duration { return s.cfg.PresignTTL }

// Resolve validates ownership and resolves every requested file before the turn is saved.
func (s *Service) Resolve(ctx context.Context, owner, thread uuid.UUID, ids []uuid.UUID) ([]db.Attachment, []a2a.FileRef, error) {
	if s.cfg.Store == nil {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, errUnavailable.Error()).WithCause(errUnavailable)
	}
	byID, err := s.lookup(ctx, owner, thread, ids)
	if err != nil {
		return nil, nil, connect.NewError(connect.CodeInternal, "could not look up attachments")
	}
	attachments := make([]db.Attachment, 0, len(ids))
	files := make([]a2a.FileRef, 0, len(ids))
	for _, id := range ids {
		att, ok := byID[id]
		if !ok {
			return nil, nil, connect.NewError(connect.CodeInvalidArgument, "one or more attachments do not belong to this chat")
		}
		file, err := s.deliver(ctx, att)
		if errors.Is(err, ErrObjectMissing) {
			return nil, nil, connect.Errorf(connect.CodeInvalidArgument, "attachment %q has expired", att.Name)
		}
		if err != nil {
			return nil, nil, connect.NewError(connect.CodeUnavailable, "could not read attachments from storage")
		}
		attachments, files = append(attachments, att), append(files, file)
	}
	return attachments, files, nil
}

func (s *Service) deliver(ctx context.Context, att db.Attachment) (a2a.FileRef, error) {
	file := a2a.FileRef{Name: att.Name, ContentType: att.ContentType}
	switch {
	case att.Expired:
		return file, ErrObjectMissing
	case att.SizeBytes <= s.cfg.InlineLimit:
		body, err := s.cfg.Store.Get(ctx, att.S3Key)
		if err != nil {
			return file, s.markMissing(ctx, att, err)
		}
		defer func() { _ = body.Close() }()
		file.Bytes, err = io.ReadAll(io.LimitReader(body, att.SizeBytes+1))
		if err == nil && int64(len(file.Bytes)) != att.SizeBytes {
			err = errors.New("attachment size changed in storage")
		}
		return file, err
	default:
		if err := s.cfg.Store.Head(ctx, att.S3Key); err != nil {
			return file, s.markMissing(ctx, att, err)
		}
		var err error
		file.URL, err = s.cfg.Store.PresignGet(ctx, att.S3Key, s.cfg.PresignTTL)
		return file, err
	}
}

// Expired checks only files referenced by the chat history. Temporary errors leave
// the last known state in place so storage availability cannot block chat history.
func (s *Service) Expired(ctx context.Context, owner, thread uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	byID, err := s.lookup(ctx, owner, thread, ids)
	if err != nil {
		return nil, err
	}
	expired := make(map[uuid.UUID]bool, len(byID))
	for id, att := range byID {
		expired[id] = att.Expired
		if !att.Expired && s.cfg.Store != nil {
			err := s.cfg.Store.Head(ctx, att.S3Key)
			if errors.Is(err, ErrObjectMissing) {
				expired[id] = errors.Is(s.markMissing(ctx, att, err), ErrObjectMissing)
			}
		}
	}
	return expired, nil
}

func (s *Service) lookup(ctx context.Context, owner, thread uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]db.Attachment, error) {
	keys := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		keys = append(keys, pg(id))
	}
	atts, err := s.q.GetOwnedAttachments(ctx, db.GetOwnedAttachmentsParams{OwnerID: pg(owner), ThreadID: pg(thread), Ids: keys})
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]db.Attachment, len(atts))
	for _, att := range atts {
		byID[fromPG(att.ID)] = att
	}
	return byID, nil
}

func (s *Service) markMissing(ctx context.Context, att db.Attachment, cause error) error {
	if errors.Is(cause, ErrObjectMissing) {
		if err := s.q.MarkAttachmentExpired(ctx, att.ID); err != nil {
			return err
		}
	}
	return cause
}

func pg(id uuid.UUID) pgtype.UUID     { return pgtype.UUID{Bytes: id, Valid: true} }
func fromPG(id pgtype.UUID) uuid.UUID { return uuid.UUID(id.Bytes) }
