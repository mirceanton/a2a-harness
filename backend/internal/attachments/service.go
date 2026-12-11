// Package attachments manages file uploads to S3-compatible storage and delivery to agents as
// A2A FileParts (presigned URL or inline bytes). Uploads are authenticated and owner-scoped.
package attachments

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// IdentityFunc resolves the caller from the request context.
type IdentityFunc func(ctx context.Context) (uuid.UUID, error)

// Config wires the attachment service.
type Config struct {
	Queries  *db.Queries
	Store    Store
	Identity IdentityFunc
	// MaxSizeBytes is the per-file upload limit; 0 means the default (32 MiB).
	MaxSizeBytes int64
	// InlineLimit is the maximum size in bytes for inline delivery; larger files get a presigned URL. Default 1 MiB.
	InlineLimit int64
	// PresignTTL is how long a presigned download URL lasts. Default 15 minutes.
	PresignTTL time.Duration
	// DownloadBaseURL is the public base URL for download links (for example https://harness.example.com).
	// When empty, download uses relative paths.
	DownloadBaseURL string
}

const (
	defaultMaxSize    = 32 << 20 // 32 MiB
	defaultInline     = 1 << 20  // 1 MiB
	defaultPresignTTL = 15 * time.Minute
	maxFields         = 2 // thread_id + one file
)

// Service handles upload, download and delivery of attachments.
type Service struct {
	cfg Config
	q   *db.Queries
}

// New creates an attachment service.
func New(cfg Config) *Service {
	if cfg.MaxSizeBytes <= 0 {
		cfg.MaxSizeBytes = defaultMaxSize
	}
	if cfg.InlineLimit <= 0 {
		cfg.InlineLimit = defaultInline
	}
	if cfg.PresignTTL <= 0 {
		cfg.PresignTTL = defaultPresignTTL
	}
	if cfg.Queries == nil {
		cfg.Queries = db.New(nil) // will be replaced by the module
	}
	return &Service{cfg: cfg, q: cfg.Queries}
}

func (s *Service) who(ctx context.Context) (uuid.UUID, error) {
	if s.cfg.Identity == nil {
		return uuid.Nil, fmt.Errorf("authentication is not configured")
	}
	id, err := s.cfg.Identity(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("sign in required")
	}
	return id, nil
}

// uploadResponse is the JSON response from POST /api/attachments.
type uploadResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	DownloadURL string `json:"download_url"`
}

// RegisterHTTP registers the plain-HTTP upload and download handlers on the provided mux.
// The caller (module) wires it via r.Route.
func (s *Service) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/api/attachments", s.handleUpload)
	mux.HandleFunc("/api/attachments/", s.handleDownload)
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	id, err := s.who(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	if s.cfg.Store == nil {
		http.Error(w, "attachments are unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseMultipartForm(s.cfg.MaxSizeBytes); err != nil {
		http.Error(w, "file too large or invalid form", http.StatusRequestEntityTooLarge)
		return
	}
	threadID := strings.TrimSpace(r.FormValue("thread_id"))
	if threadID == "" {
		http.Error(w, "thread_id is required", http.StatusBadRequest)
		return
	}
	tid, err := uuid.Parse(threadID)
	if err != nil {
		http.Error(w, "invalid thread_id", http.StatusBadRequest)
		return
	}
	if r.MultipartForm != nil && len(r.MultipartForm.File) > maxFields {
		http.Error(w, "too many fields", http.StatusBadRequest)
		return
	}
	files, ok := r.MultipartForm.File["file"]
	if !ok || len(files) == 0 {
		http.Error(w, "file part is required", http.StatusBadRequest)
		return
	}
	// Only accept the first file.
	fh := files[0]
	file, err := fh.Open()
	if err != nil {
		http.Error(w, "cannot read uploaded file", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()

	// Validate thread ownership: the caller must own the thread.
	_, err = s.q.GetOwnedThread(r.Context(), db.GetOwnedThreadParams{ID: pg(tid), OwnerID: pg(id)})
	if err != nil {
		http.Error(w, "thread not found", http.StatusNotFound)
		return
	}

	// Detect content type.
	contentType := fh.Header.Get("Content-Type")
	if contentType == "" {
		contentType = sniffContentType(fh.Filename)
	}

	// Generate a unique S3 key.
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s3Key := fmt.Sprintf("%s/%s/%s", tid.String(), hex.EncodeToString(keyBytes), sanitizeName(fh.Filename))

	// Upload to S3.
	if err := s.cfg.Store.Put(r.Context(), s3Key, contentType, file); err != nil {
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}

	// Record in DB.
	att, err := s.q.CreateAttachment(r.Context(), db.CreateAttachmentParams{
		OwnerID:     pg(id),
		ThreadID:    pg(tid),
		S3Key:       s3Key,
		Name:        fh.Filename,
		ContentType: contentType,
		SizeBytes:   fh.Size,
	})
	if err != nil {
		http.Error(w, "upload failed", http.StatusInternalServerError)
		return
	}

	resp := uploadResponse{
		ID:          fromPG(att.ID).String(),
		Name:        att.Name,
		ContentType: att.ContentType,
		SizeBytes:   att.SizeBytes,
		DownloadURL: s.downloadURL(fromPG(att.ID).String()),
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Service) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Extract attachment ID from URL: /api/attachments/{id}
	rest := strings.TrimPrefix(r.URL.Path, "/api/attachments/")
	if rest == "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	attID := strings.SplitN(rest, "/", 2)[0] // strip any trailing sub-path
	aid, err := uuid.Parse(attID)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	id, err := s.who(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}

	att, err := s.q.GetAttachment(r.Context(), db.GetAttachmentParams{ID: pg(aid), OwnerID: pg(id)})
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	if att.Expired {
		http.Error(w, "this file has expired and is no longer available", http.StatusGone)
		return
	}
	if s.cfg.Store == nil {
		http.Error(w, "attachments are unavailable", http.StatusServiceUnavailable)
		return
	}

	// Check if the object still exists in S3.
	if err := s.cfg.Store.Head(r.Context(), att.S3Key); err != nil {
		// S3 removed it; mark as expired.
		_ = s.q.MarkAttachmentExpired(r.Context(), att.ID)
		http.Error(w, "this file has expired and is no longer available", http.StatusGone)
		return
	}

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", att.ContentType)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", att.SizeBytes))
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, att.Name))
		w.WriteHeader(http.StatusOK)
		return
	}

	// Proxy the content directly.
	body, contentType, err := s.cfg.Store.Get(r.Context(), att.S3Key)
	if err != nil {
		http.Error(w, "file not found", http.StatusInternalServerError)
		return
	}
	defer func() { _ = body.Close() }()

	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", att.ContentType)
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", att.SizeBytes))
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, att.Name))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

func (s *Service) downloadURL(id string) string {
	if s.cfg.DownloadBaseURL == "" {
		return "/api/attachments/" + id
	}
	return strings.TrimRight(s.cfg.DownloadBaseURL, "/") + "/api/attachments/" + id
}

// Delivery returns A2A-compatible file parts for a thread's attachments. For each attachment:
// - if its size is ≤ InlineLimit, the bytes are read from S3 and returned as inline RawPart
// - otherwise a presigned URL is generated
// Expired attachments are skipped.
func (s *Service) Delivery(ctx context.Context, attIDs []uuid.UUID) ([]a2a.FileRef, error) {
	if len(attIDs) == 0 {
		return nil, nil
	}
	if s.cfg.Store == nil {
		return nil, fmt.Errorf("attachments are unavailable")
	}
	var out []a2a.FileRef
	for _, aid := range attIDs {
		att, err := s.q.GetAttachmentByID(ctx, pg(aid))
		if err != nil {
			continue // skip attachments that don't exist
		}
		if att.Expired {
			continue // skip expired
		}
		if err := s.cfg.Store.Head(ctx, att.S3Key); err != nil {
			// S3 lifecycle removed it; mark expired.
			_ = s.q.MarkAttachmentExpired(ctx, att.ID)
			continue
		}
		df := a2a.FileRef{
			Name:        att.Name,
			ContentType: att.ContentType,
		}
		if att.SizeBytes <= s.cfg.InlineLimit {
			body, ct, err := s.cfg.Store.Get(ctx, att.S3Key)
			if err != nil {
				continue
			}
			data, err := io.ReadAll(body)
			_ = body.Close()
			if err != nil {
				continue
			}
			df.Bytes = data
			if ct != "" {
				df.ContentType = ct
			}
		} else {
			url, err := s.cfg.Store.PresignGet(ctx, att.S3Key, s.cfg.PresignTTL)
			if err != nil {
				continue
			}
			df.URL = url
		}
		out = append(out, df)
	}
	return out, nil
}

// ValidateOwnership checks that the caller owns all the given attachment IDs and they belong to the given thread.
func (s *Service) ValidateOwnership(ctx context.Context, ownerID, threadID uuid.UUID, attIDs []uuid.UUID) ([]db.Attachment, error) {
	if len(attIDs) == 0 {
		return nil, nil
	}
	atts, err := s.q.GetAttachmentsByIDs(ctx, db.GetAttachmentsByIDsParams{
		ThreadID: pg(threadID),
		Column2:  uuids(attIDs),
	})
	if err != nil {
		return nil, fmt.Errorf("attachments: %w", err)
	}
	if len(atts) != len(attIDs) {
		return nil, fmt.Errorf("one or more attachment IDs are invalid for this thread")
	}
	// Check none are expired.
	for _, a := range atts {
		if a.OwnerID != pg(ownerID) {
			return nil, fmt.Errorf("one or more attachment IDs are invalid for this thread")
		}
		if a.Expired {
			return nil, fmt.Errorf("attachment %q has expired", a.Name)
		}
	}
	return atts, nil
}

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }
func fromPG(id pgtype.UUID) uuid.UUID {
	if !id.Valid {
		return uuid.Nil
	}
	return uuid.UUID(id.Bytes)
}

func uuids(ids []uuid.UUID) []pgtype.UUID {
	out := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		out[i] = pg(id)
	}
	return out
}

func sanitizeName(name string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, name)
}

func sniffContentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	case ".md":
		return "text/markdown"
	case ".json":
		return "application/json"
	case ".xml":
		return "application/xml"
	case ".html", ".htm":
		return "text/html"
	case ".css":
		return "text/css"
	case ".js":
		return "application/javascript"
	case ".csv":
		return "text/csv"
	case ".zip":
		return "application/zip"
	case ".mp3":
		return "audio/mpeg"
	case ".mp4":
		return "video/mp4"
	case ".wav":
		return "audio/wav"
	default:
		return "application/octet-stream"
	}
}
