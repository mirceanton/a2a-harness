package branding

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// Handler serves runtime config and branding assets.
type Handler struct {
	store                *Store
	logger               *slog.Logger
	attachmentsAvailable func() bool
}

// NewHandler returns an http.Handler for the branding endpoints.
func NewHandler(dir string, logger *slog.Logger) http.Handler {
	return newHandler(dir, logger)
}

func newHandler(dir string, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{store: NewStore(dir), logger: logger}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/config" {
		h.handleConfig(w, r)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, "/api/branding/")
	if sub == r.URL.Path {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Normalise: the mux may drop or keep the leading slash.
	sub = strings.TrimPrefix(sub, "/")

	switch {
	case sub == "config" || sub == "config/":
		h.handleConfig(w, r) // Compatibility with older frontend builds.
	case sub == "custom.css" || sub == "custom.css/":
		h.handleCSS(w, r)
	case sub == "manifest.webmanifest" || sub == "manifest.webmanifest/":
		h.handleManifest(w, r)
	case isIconPath(sub):
		h.handleIcon(w, r, sub)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// isIconPath returns true for whitelisted icon filenames.
func isIconPath(sub string) bool {
	if _, ok := allowedIconNames[sub]; ok {
		return true
	}
	// Also strip trailing slash for robustness.
	trimmed := strings.TrimSuffix(sub, "/")
	_, ok := allowedIconNames[trimmed]
	return ok
}

func (h *Handler) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	cfg, err := h.store.AppConfig()
	if err != nil {
		h.logger.Error("branding config", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	cfg.Features["attachments"] = h.attachmentsAvailable != nil && h.attachmentsAvailable()
	body, err := json.Marshal(cfg)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etagFor(body))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}

func (h *Handler) handleCSS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data, etag, err := h.store.CSS()
	if err != nil {
		h.logger.Error("branding css", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	// Empty stylesheet is valid; return 200 with empty body.
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet && data != nil {
		_, _ = w.Write(data)
	}
}

func (h *Handler) handleManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	bc, err := h.store.BrandingConfig()
	if err != nil {
		h.logger.Error("branding manifest", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	manifest := map[string]any{
		"name":             bc.AppName,
		"short_name":       bc.ShortName,
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"theme_color":      bc.ThemeColor,
		"background_color": bc.BackgroundColor,
		"icons": []map[string]any{
			{
				"src":     "/api/branding/icon-192.png",
				"sizes":   "192x192",
				"type":    "image/png",
				"purpose": "any maskable",
			},
			{
				"src":     "/api/branding/icon-512.png",
				"sizes":   "512x512",
				"type":    "image/png",
				"purpose": "any maskable",
			},
		},
		"share_target": map[string]any{
			"action":  "/share-target",
			"method":  "POST",
			"enctype": "multipart/form-data",
			"params": map[string]any{
				"title": "title",
				"text":  "text",
				"url":   "url",
				"files": []map[string]any{
					{"name": "files", "accept": []string{"*/*"}},
				},
			},
		},
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etagFor(body))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
}

// allowedIconNames is the set of icon filenames we serve.
var allowedIconNames = map[string]struct{}{
	"icon.svg":             {},
	"icon.png":             {},
	"icon-192.png":         {},
	"icon-512.png":         {},
	"apple-touch-icon.png": {},
}

func (h *Handler) handleIcon(w http.ResponseWriter, r *http.Request, name string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := allowedIconNames[name]; !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Try operator-provided icon first.
	data, etag, err := h.store.Icon(name)
	if err != nil {
		h.logger.Error("branding icon", "name", name, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// Fall back to embedded default.
	if data == nil {
		data, err = DefaultIcons.ReadFile("defaults/" + name)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		etag = etagFor(data)
	}
	ct := mime.TypeByExtension(filepath.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	// Icons are versioned by content; short client-side caching is safe.
	w.Header().Set("Cache-Control", "public, max-age=300")
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}

func etagFor(data []byte) string {
	return fmt.Sprintf(`"%x"`, hashBytes(data))
}
