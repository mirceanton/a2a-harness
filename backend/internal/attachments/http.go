package attachments

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	contentType, _, _ := mime.ParseMediaType(fh.Header.Get("Content-Type"))
	if contentType == "" || contentType == "application/octet-stream" {
		if guessed, _, _ := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(fh.Filename))); guessed != "" {
			contentType = guessed
		}
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := thread.String() + "/" + uuid.NewString()
	if err := s.cfg.Store.Put(ctx, key, contentType, file, fh.Size); err != nil {
		http.Error(w, "attachment storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	att, err := s.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID: pg(owner), ThreadID: pg(thread), S3Key: key,
		Name: fh.Filename, ContentType: contentType, SizeBytes: fh.Size,
	})
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.cfg.Store.Remove(cleanup, key)
		http.Error(w, "upload failed", http.StatusInternalServerError)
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
