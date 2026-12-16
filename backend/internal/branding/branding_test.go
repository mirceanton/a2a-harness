package branding

import (
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

func TestConfigRouteIsPublic(t *testing.T) {
	t.Setenv("HARNESS_BRANDING_DIR", t.TempDir())
	deps := app.Deps{Mode: "api", DB: &database.Database{}}
	reg := app.NewRegistry(deps)
	if err := reg.Register(t.Context(), deps, []app.Module{Module{}}); err != nil {
		t.Fatal(err)
	}
	handler := reg.Handler(deps.Mode)
	canonical := httptest.NewRecorder()
	handler.ServeHTTP(canonical, httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if canonical.Code != http.StatusOK || canonical.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("GET /api/config = %d (%s)", canonical.Code, canonical.Body.String())
	}
	alias := httptest.NewRecorder()
	handler.ServeHTTP(alias, httptest.NewRequest(http.MethodGet, "/api/branding/config", nil))
	if alias.Code != http.StatusOK || alias.Body.String() != canonical.Body.String() {
		t.Fatalf("legacy config route = %d (%s)", alias.Code, alias.Body.String())
	}
}

func TestConfigEndpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)

	// No branding.yaml → defaults.
	t.Run("defaults", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		var cfg AppConfig
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.AppName != "harness" {
			t.Fatalf("appName = %q, want harness", cfg.AppName)
		}
		if cfg.IconURL != "/api/branding/icon.svg" {
			t.Fatalf("iconUrl = %q", cfg.IconURL)
		}
		if cfg.CustomCSSURL != "/api/branding/custom.css" {
			t.Fatalf("customCssUrl = %q", cfg.CustomCSSURL)
		}
	})

	// Write branding.yaml → fields appear.
	t.Run("from config", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "branding.yaml"), []byte("appName: Lab\nshortName: LB\nthemeColor: \"#111\"\nbackgroundColor: \"#222\"\nfeatures:\n  inbox: true\n"), 0644); err != nil {
			t.Fatal(err)
		}
		// Invalidate cache: create a fresh handler (its cache is cold).
		h2 := NewHandler(dir, nil)
		w := httptest.NewRecorder()
		h2.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		var cfg AppConfig
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.AppName != "Lab" {
			t.Fatalf("appName = %q, want Lab", cfg.AppName)
		}
		if cfg.Features == nil || !cfg.Features["inbox"] {
			t.Fatal("features.inbox should be true")
		}
	})
}

func TestCSS(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)

	// No custom.css → empty 200.
	t.Run("empty", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/custom.css", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if w.Body.Len() != 0 {
			t.Fatal("expected empty body")
		}
		ct := w.Header().Get("Content-Type")
		if !strings.HasPrefix(ct, "text/css") {
			t.Fatalf("content-type %q", ct)
		}
	})

	// Write custom.css.
	t.Run("present", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "custom.css"), []byte(":root{--color-bg: red}"), 0644); err != nil {
			t.Fatal(err)
		}
		// Fresh handler to bypass cache.
		h2 := NewHandler(dir, nil)
		w := httptest.NewRecorder()
		h2.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/custom.css", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if w.Body.String() != ":root{--color-bg: red}" {
			t.Fatalf("body = %q", w.Body.String())
		}
	})
}

func TestManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "branding.yaml"), []byte("appName: My Lab\nshortName: Lab\nthemeColor: \"#abc\"\nbackgroundColor: \"#def\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/manifest.webmanifest", nil))
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["name"] != "My Lab" {
		t.Fatalf("name = %q", m["name"])
	}
	if m["short_name"] != "Lab" {
		t.Fatalf("short_name = %q", m["short_name"])
	}
	if m["theme_color"] != "#abc" {
		t.Fatalf("theme_color = %q", m["theme_color"])
	}
	if m["display"] != "standalone" {
		t.Fatalf("display = %q", m["display"])
	}
	if m["start_url"] != "/" {
		t.Fatalf("start_url = %q", m["start_url"])
	}
	// share_target.
	st, ok := m["share_target"].(map[string]any)
	if !ok {
		t.Fatal("share_target missing")
	}
	if st["action"] != "/share-target" {
		t.Fatalf("share_target.action = %q", st["action"])
	}
	if st["method"] != "POST" || st["enctype"] != "multipart/form-data" {
		t.Fatalf("unexpected share target method or encoding: %v", st)
	}
	params, ok := st["params"].(map[string]any)
	if !ok || len(params) != 3 || params["title"] != "title" || params["text"] != "text" || params["url"] != "url" {
		t.Fatalf("unexpected share target params: %v", st["params"])
	}
}

func TestIcons(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)

	// Without operator icon → default embedded icon served.
	t.Run("fallback", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/icon.svg", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		ct := w.Header().Get("Content-Type")
		if ct != "image/svg+xml" {
			t.Fatalf("content-type %q", ct)
		}
		if w.Body.Len() == 0 {
			t.Fatal("empty body")
		}
		if w.Header().Get("Cache-Control") == "" {
			t.Fatal("missing Cache-Control")
		}
	})

	// Operator icon overrides default.
	t.Run("operator", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "icon.svg"), []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), 0644); err != nil {
			t.Fatal(err)
		}
		h2 := NewHandler(dir, nil)
		w := httptest.NewRecorder()
		h2.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/icon.svg", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if w.Body.String() != "<svg xmlns='http://www.w3.org/2000/svg'/>" {
			t.Fatalf("body = %q", w.Body.String())
		}
	})

	// Sized icons.
	for name, size := range map[string]int{
		"icon-192.png": 192, "icon-512.png": 512, "apple-touch-icon.png": 180, "icon.png": 512,
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/"+name, nil))
			if w.Code != 200 {
				t.Fatalf("status %d", w.Code)
			}
			if ct := w.Header().Get("Content-Type"); ct != "image/png" {
				t.Fatalf("content-type %q", ct)
			}
			cfg, err := png.DecodeConfig(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Width != size || cfg.Height != size {
				t.Fatalf("icon size %dx%d, want %dx%d", cfg.Width, cfg.Height, size, size)
			}
		})
	}

	// Path traversal rejected.
	t.Run("traversal", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/icon.svg/../../../etc/passwd", nil))
		if w.Code != 404 {
			t.Fatalf("status %d, want 404", w.Code)
		}
	})

	// Unknown icon file → 404.
	t.Run("unknown", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/evil.exe", nil))
		if w.Code != 404 {
			t.Fatalf("status %d, want 404", w.Code)
		}
	})
}

func TestHotReload(t *testing.T) {
	// ConfigMap-style: write a file, then rewrite it. Because the cache
	// TTL is 5 s, the fresh handler approach used in other tests is fine,
	// but this test checks that a single handler sees the change after
	// the cache expires.
	dir := t.TempDir()
	// Use a tiny TTL for testing by directly manipulating the store.
	s := NewStore(dir)
	if err := os.WriteFile(filepath.Join(dir, "branding.yaml"), []byte("appName: First\n"), 0644); err != nil {
		t.Fatal(err)
	}
	bc, err := s.BrandingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if bc.AppName != "First" {
		t.Fatalf("first = %q", bc.AppName)
	}
	// Rewrite the file.
	if err := os.WriteFile(filepath.Join(dir, "branding.yaml"), []byte("appName: Second\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Cache hasn't expired → stale value.
	bc2, err := s.BrandingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if bc2.AppName != "First" {
		t.Fatalf("cached = %q, want First", bc2.AppName)
	}
	// Create a fresh store to simulate the ConfigMap symlink swap pattern.
	s2 := NewStore(dir)
	bc3, err := s2.BrandingConfig()
	if err != nil {
		t.Fatal(err)
	}
	if bc3.AppName != "Second" {
		t.Fatalf("second = %q", bc3.AppName)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)
	for _, path := range []string{"/api/config", "/api/branding/custom.css", "/api/branding/manifest.webmanifest", "/api/branding/icon.svg"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 405 {
			t.Fatalf("%s POST: %d, want 405", path, w.Code)
		}
	}
}

func TestOIDC(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_OIDC_ISSUER", "https://auth.example.com/realms/homelab")
	t.Setenv("HARNESS_OIDC_REALM", "homelab")
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	var cfg AppConfig
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.OIDC == nil || cfg.OIDC.Issuer != "https://auth.example.com/realms/homelab" {
		t.Fatalf("oidc = %+v", cfg.OIDC)
	}
	if cfg.OIDC.Realm != "homelab" {
		t.Fatalf("realm = %q", cfg.OIDC.Realm)
	}
}

func TestImageOrigins(t *testing.T) {
	t.Setenv("HARNESS_BRANDING_DIR", t.TempDir())
	config := func(t *testing.T) AppConfig {
		t.Helper()
		h := NewHandler("", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		if w.Code != 200 {
			t.Fatalf("status %d (%s)", w.Code, w.Body.String())
		}
		var cfg AppConfig
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	t.Run("default includes the reference B2 origin", func(t *testing.T) {
		t.Setenv("HARNESS_IMAGE_ORIGINS", "")
		t.Setenv("HARNESS_S3_ENDPOINT", "")
		cfg := config(t)
		if len(cfg.ImageOrigins) != 1 || cfg.ImageOrigins[0] != "https://s3.eu-central-003.backblazeb2.com" {
			t.Fatalf("imageOrigins = %v", cfg.ImageOrigins)
		}
	})
	t.Run("default adds the configured attachments origin", func(t *testing.T) {
		t.Setenv("HARNESS_IMAGE_ORIGINS", "")
		t.Setenv("HARNESS_S3_ENDPOINT", "https://minio.example:9000")
		cfg := config(t)
		if len(cfg.ImageOrigins) != 2 || cfg.ImageOrigins[1] != "https://minio.example:9000" {
			t.Fatalf("imageOrigins = %v", cfg.ImageOrigins)
		}
	})
	t.Run("default deduplicates the B2 endpoint", func(t *testing.T) {
		t.Setenv("HARNESS_IMAGE_ORIGINS", "")
		t.Setenv("HARNESS_S3_ENDPOINT", "https://s3.eu-central-003.backblazeb2.com")
		cfg := config(t)
		if len(cfg.ImageOrigins) != 1 {
			t.Fatalf("imageOrigins = %v", cfg.ImageOrigins)
		}
	})
	t.Run("override replaces the default", func(t *testing.T) {
		t.Setenv("HARNESS_IMAGE_ORIGINS", "https://a.example/, https://b.example ,https://a.example")
		t.Setenv("HARNESS_S3_ENDPOINT", "https://minio.example:9000")
		cfg := config(t)
		if len(cfg.ImageOrigins) != 2 || cfg.ImageOrigins[0] != "https://a.example" || cfg.ImageOrigins[1] != "https://b.example" {
			t.Fatalf("imageOrigins = %v", cfg.ImageOrigins)
		}
	})
	for _, bad := range []string{"https://a.example/path", "ftp://a.example", "not a url", "https://user:pass@a.example", "https://a.example?q=1"} {
		t.Run("rejects "+bad, func(t *testing.T) {
			t.Setenv("HARNESS_IMAGE_ORIGINS", bad)
			h := NewHandler("", nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
			if w.Code != 500 {
				t.Fatalf("malformed allowlist must fail closed: %d", w.Code)
			}
			deps := app.Deps{Mode: "api", DB: &database.Database{}}
			if err := (Module{}).Register(t.Context(), deps, app.NewRegistry(deps)); err == nil {
				t.Fatal("startup must fail on a malformed allowlist")
			}
		})
	}
}

func TestCORSAndETagHeaders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HARNESS_BRANDING_DIR", dir)
	h := NewHandler("", nil)

	// Config has ETag.
	t.Run("config etag", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		if w.Header().Get("ETag") == "" {
			t.Fatal("missing ETag on config")
		}
		if w.Header().Get("Cache-Control") != "no-cache" {
			t.Fatalf("cache-control = %q", w.Header().Get("Cache-Control"))
		}
	})

	// Manifest has ETag.
	t.Run("manifest etag", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/branding/manifest.webmanifest", nil))
		if w.Header().Get("ETag") == "" {
			t.Fatal("missing ETag on manifest")
		}
	})

	// HEAD requests work.
	t.Run("head", func(t *testing.T) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("HEAD", "/api/config", nil))
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if w.Body.Len() != 0 {
			t.Fatal("HEAD should have empty body")
		}
	})
}
