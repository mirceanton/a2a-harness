// Package renders ingests agent-produced images into the attachments S3 store and returns presigned
// GET URLs the chat renders inline. Uploads authenticate with the agent's Keycloak service-account
// bearer token — verified like the MCP endpoint's caller tokens — and require the harness.render-upload
// realm role. The role is granted to service accounts in GitOps; this package only enforces it.
package renders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
)

// UploadRole is the Keycloak realm role (realm_access.roles) an identity must hold to upload renders.
const UploadRole = "harness.render-upload"

// MaxRenderBytes caps a single render at 10 MiB.
const MaxRenderBytes = 10 << 20

const (
	maxCaptionBytes = 1024
	// Sustained 20 uploads per minute per identity, burst 5.
	rateEvery = 3 * time.Second
	rateBurst = 5
)

// imageTypes are the MIME types a render may have, decided by sniffing the bytes, never by the
// declared Content-Type alone. SVG is deliberately absent: it can carry scripts.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

// tokenVerifier verifies a bearer token (oidc.IDTokenVerifier; tests stub it), as the MCP endpoint does.
type tokenVerifier interface {
	Verify(ctx context.Context, rawToken string) (*oidc.IDToken, error)
}

type handler struct {
	verifier   tokenVerifier
	store      attachments.Store
	presignTTL time.Duration
	maxBytes   int64
	logger     *slog.Logger
	limits     *identityLimiter
}

type uploadResponse struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	Bytes       int64  `json:"bytes"`
	ExpiresAt   string `json:"expires_at"`
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bearer, ok := bearerToken(r)
	if !ok {
		unauthorized(w, "missing bearer token")
		return
	}
	idToken, err := h.verifier.Verify(ctx, bearer)
	if err != nil {
		unauthorized(w, "invalid token")
		return
	}
	var claims struct {
		RealmAccess struct {
			Roles []string `json:"roles"`
		} `json:"realm_access"`
	}
	if err := idToken.Claims(&claims); err != nil || idToken.Subject == "" {
		unauthorized(w, "invalid token claims")
		return
	}
	if !slices.Contains(claims.RealmAccess.Roles, UploadRole) {
		http.Error(w, "the "+UploadRole+" realm role is required", http.StatusForbidden)
		return
	}
	if h.store == nil {
		http.Error(w, "renders are unavailable", http.StatusServiceUnavailable)
		return
	}
	if !h.limits.allow(idToken.Subject, time.Now()) {
		http.Error(w, "render upload rate limit exceeded", http.StatusTooManyRequests)
		return
	}
	// Bound the entire request as well as the file; ParseMultipartForm's argument
	// alone controls memory, not the amount of data an upload may consume.
	r.Body = http.MaxBytesReader(w, r.Body, h.maxBytes+(64<<10))
	if err := r.ParseMultipartForm(min(h.maxBytes, 1<<20)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		} else {
			h.logger.WarnContext(ctx, "renders: parse upload form", "error", err)
			http.Error(w, "invalid upload form", http.StatusBadRequest)
		}
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	files := r.MultipartForm.File["file"]
	if len(files) != 1 || len(r.MultipartForm.File) != 1 {
		http.Error(w, "exactly one file is required", http.StatusBadRequest)
		return
	}
	// The caption is advisory: accepted and bounded, but not persisted. The agent puts the caption
	// in its message text next to the image markdown.
	if captions := r.MultipartForm.Value["caption"]; len(captions) > 1 || (len(captions) == 1 && len(captions[0]) > maxCaptionBytes) {
		http.Error(w, "caption must be one text field of at most 1 KiB", http.StatusBadRequest)
		return
	}
	fh := files[0]
	if fh.Size > h.maxBytes {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return
	}
	file, err := fh.Open()
	if err != nil {
		http.Error(w, "cannot read uploaded file", http.StatusInternalServerError)
		return
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, h.maxBytes+1))
	if err != nil {
		http.Error(w, "cannot read uploaded file", http.StatusInternalServerError)
		return
	}
	if int64(len(data)) > h.maxBytes {
		http.Error(w, "file too large", http.StatusRequestEntityTooLarge)
		return
	}
	// The sniffed type is authoritative; a declared type that disagrees with it is rejected.
	contentType := http.DetectContentType(data)
	if !imageTypes[contentType] {
		http.Error(w, "only PNG, JPEG, WebP or GIF images are accepted", http.StatusUnsupportedMediaType)
		return
	}
	if declared, _, _ := mime.ParseMediaType(fh.Header.Get("Content-Type")); declared != "" && declared != "application/octet-stream" && declared != contentType {
		http.Error(w, "declared content type does not match the image", http.StatusUnsupportedMediaType)
		return
	}
	// Renders belong to no chat: a random key under renders/, no identity in the path.
	key := "renders/" + uuid.NewString()
	if err := h.store.Put(ctx, key, contentType, bytes.NewReader(data), int64(len(data))); err != nil {
		h.logger.ErrorContext(ctx, "renders: store image", "error", err)
		http.Error(w, "render storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	url, err := h.store.PresignGet(ctx, key, h.presignTTL)
	if err != nil {
		h.logger.ErrorContext(ctx, "renders: presign image", "error", err)
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = h.store.Remove(cleanup, key)
		http.Error(w, "render storage is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(uploadResponse{
		URL: url, ContentType: contentType, Bytes: int64(len(data)),
		ExpiresAt: time.Now().Add(h.presignTTL).UTC().Format(time.RFC3339),
	})
}

// bearerToken extracts the Authorization bearer, the scheme agent sandboxes use.
func bearerToken(r *http.Request) (string, bool) {
	value := r.Header.Get("Authorization")
	scheme, token, ok := strings.Cut(value, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
		return "", false
	}
	return strings.TrimSpace(token), true
}

// unauthorized answers 401 with a bearer challenge.
func unauthorized(w http.ResponseWriter, message string) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, message, http.StatusUnauthorized)
}
