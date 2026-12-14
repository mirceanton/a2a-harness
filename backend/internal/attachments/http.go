package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

const route = "/api/attachments"

type uploadResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	DownloadURL string `json:"download_url"`
}

func (s *Service) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST "+route, s.handleUpload)
	mux.HandleFunc("GET "+route+"/{id}", s.handleDownload)
}

func (s *Service) handleUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	owner, err := s.cfg.Identity(ctx)
	if err != nil {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	if s.cfg.Store == nil {
		http.Error(w, errUnavailable.Error(), http.StatusServiceUnavailable)
		return
	}
	// Bound the entire request as well as the file; ParseMultipartForm's argument
	// alone controls memory, not the amount of data an upload may consume.
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxSizeBytes+(64<<10))
	if err := r.ParseMultipartForm(min(s.cfg.MaxSizeBytes, 1<<20)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		} else {
			s.cfg.Logger.WarnContext(ctx, "parse upload form", "error", err)
			http.Error(w, "invalid upload form", http.StatusBadRequest)
		}
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	fields, files := r.MultipartForm.Value["thread_id"], r.MultipartForm.File["file"]
	if len(fields) != 1 || len(files) != 1 || len(r.MultipartForm.File) != 1 {
		http.Error(w, "one thread_id and one file are required", http.StatusBadRequest)
		return
	}
	thread, err := uuid.Parse(fields[0])
	if err != nil {
		http.Error(w, "invalid thread_id", http.StatusBadRequest)
		return
	}
	fh := files[0]
	if fh.Size > s.cfg.MaxSizeBytes {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return
	}
	_, err = s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: pg(thread), OwnerID: pg(owner)})
	if err != nil {
		writeLookupError(w, err)
		return
	}
	file, err := fh.Open()
	if err != nil {
		http.Error(w, "cannot read uploaded file", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()
	att, err := s.save(ctx, owner, thread, fh.Filename, fh.Header.Get("Content-Type"), file, fh.Size)
	if err != nil {
		http.Error(w, "attachment storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	id := fromPG(att.ID).String()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(uploadResponse{
		ID: id, Name: att.Name, ContentType: att.ContentType, SizeBytes: att.SizeBytes, DownloadURL: route + "/" + id,
	})
}

// SaveGenerated binds raw agent output to the authenticated run, never to
// identifiers, storage keys or download locations supplied by the agent.
func (s *Service) SaveGenerated(ctx context.Context, owner, thread uuid.UUID, name, mediaType string, data []byte) (*harnessv1.Attachment, error) {
	if s.cfg.Store == nil || int64(len(data)) > s.cfg.MaxSizeBytes {
		return nil, errUnavailable
	}
	if _, err := s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: pg(thread), OwnerID: pg(owner)}); err != nil {
		return nil, err
	}
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == ".." || name == "/" || len(name) > 255 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		name = "attachment"
	}
	att, err := s.save(ctx, owner, thread, name, mediaType, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	id := fromPG(att.ID).String()
	return &harnessv1.Attachment{Id: id, Name: att.Name, ContentType: att.ContentType, SizeBytes: att.SizeBytes, DownloadUrl: route + "/" + id}, nil
}

func (s *Service) save(ctx context.Context, owner, thread uuid.UUID, name, mediaType string, file io.Reader, size int64) (db.Attachment, error) {
	contentType, _, _ := mime.ParseMediaType(mediaType)
	if contentType == "" || contentType == "application/octet-stream" {
		if guessed, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name))); guessed != "" {
			contentType = guessed
		}
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := thread.String() + "/" + uuid.NewString()
	if err := s.cfg.Store.Put(ctx, key, contentType, file, size); err != nil {
		return db.Attachment{}, err
	}
	att, err := s.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID: pg(owner), ThreadID: pg(thread), S3Key: key,
		Name: name, ContentType: contentType, SizeBytes: size,
	})
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.cfg.Store.Remove(cleanup, key)
	}
	return att, err
}

func (s *Service) handleDownload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	owner, err := s.cfg.Identity(ctx)
	if err != nil {
		http.Error(w, "sign in required", http.StatusUnauthorized)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	att, err := s.q.GetAttachment(ctx, db.GetAttachmentParams{ID: pg(id), OwnerID: pg(owner)})
	if err != nil {
		writeLookupError(w, err)
		return
	}
	if _, err := s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: att.ThreadID, OwnerID: pg(owner)}); err != nil {
		writeLookupError(w, err)
		return
	}
	s.ServeDownload(w, r, att)
}

// ServeDownload streams an attachment already authorized by the caller.
func (s *Service) ServeDownload(w http.ResponseWriter, r *http.Request, att db.Attachment) {
	ctx := r.Context()
	var err error
	w.Header().Set("Cache-Control", "private, no-store")
	switch {
	case att.Expired:
		err = ErrObjectMissing
	case s.cfg.Store == nil:
		err = errUnavailable
	case r.Method == http.MethodHead:
		err = s.cfg.Store.Head(ctx, att.S3Key)
	default:
		var body io.ReadCloser
		body, err = s.cfg.Store.Get(ctx, att.S3Key)
		if err == nil {
			defer func() { _ = body.Close() }()
			writeDownloadHeaders(w, att)
			_, _ = io.Copy(w, body)
			return
		}
	}
	if !att.Expired {
		err = s.markMissing(ctx, att, err)
	}
	switch {
	case errors.Is(err, ErrObjectMissing):
		http.Error(w, "this file has expired", http.StatusGone)
	case err != nil:
		http.Error(w, "attachment storage is unavailable", http.StatusServiceUnavailable)
	default:
		writeDownloadHeaders(w, att)
		w.WriteHeader(http.StatusOK)
	}
}

func writeLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
	} else {
		http.Error(w, "attachment lookup failed", http.StatusInternalServerError)
	}
}

func writeDownloadHeaders(w http.ResponseWriter, att db.Attachment) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", att.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(att.SizeBytes, 10))
	// Uploaded HTML/SVG must not execute on the harness origin.
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": att.Name}))
}
