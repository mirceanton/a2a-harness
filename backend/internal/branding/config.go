// Package branding serves operator-controlled branding (name, icon, CSS,
// manifest) and a public /api/config endpoint consumed by the
// frontend's loadConfig() (frontend/src/lib/config.ts). All files are
// re-read on every request with a short cache so Kubernetes ConfigMap
// updates (which swap symlinks) take effect without a restart.
package branding

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// BrandingConfig is the decoded branding.yaml file.
type BrandingConfig struct {
	AppName         string          `yaml:"appName"`
	ShortName       string          `yaml:"shortName"`
	ThemeColor      string          `yaml:"themeColor"`
	BackgroundColor string          `yaml:"backgroundColor"`
	Features        map[string]bool `yaml:"features"`
}

// AppConfig is the JSON returned by GET /api/config (matches the
// frontend's AppConfig interface).
type AppConfig struct {
	AppName      string          `json:"appName"`
	IconURL      string          `json:"iconUrl,omitempty"`
	CustomCSSURL string          `json:"customCssUrl,omitempty"`
	OIDC         *OIDCInfo       `json:"oidc,omitempty"`
	Features     map[string]bool `json:"features,omitempty"`
	// ImageOrigins are the origins whose images the chat renders inline (agent renders).
	ImageOrigins []string `json:"imageOrigins,omitempty"`
}

// OIDCInfo contains non-secret OIDC details for the frontend.
type OIDCInfo struct {
	Issuer string `json:"issuer,omitempty"`
	Realm  string `json:"realm,omitempty"`
}

// fileCache is a small TTL-based cache for a single file's content and hash.
type fileCache struct {
	mu        sync.Mutex
	path      string
	data      []byte
	etag      string
	expiresAt time.Time
	ttl       time.Duration
}

func newFileCache(path string, ttl time.Duration) *fileCache {
	return &fileCache{path: path, ttl: ttl}
}

// get returns the cached content and ETag if still fresh, otherwise re-reads
// the file. A missing file returns nil and no error.
func (c *fileCache) get() ([]byte, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expiresAt) {
		return c.data, c.etag, nil
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		if os.IsNotExist(err) {
			c.data = nil
			c.etag = ""
			c.expiresAt = time.Now().Add(c.ttl)
			return nil, "", nil
		}
		return nil, "", err
	}
	c.data = data
	c.etag = fmt.Sprintf(`"%x"`, sha256.Sum256(data))
	c.expiresAt = time.Now().Add(c.ttl)
	return c.data, c.etag, nil
}

// Store loads the branding configuration and sets up the caches.
type Store struct {
	dir       string
	cfgCache  *fileCache
	cssCache  *fileCache
	iconCache map[string]*fileCache // filename -> cache
	iconDir   string
	mu        sync.Mutex
}

// NewStore creates a Store. dir is HARNESS_BRANDING_DIR; empty means no
// operator branding.
func NewStore(dir string) *Store {
	if dir == "" {
		dir = os.Getenv("HARNESS_BRANDING_DIR")
		if dir == "" {
			dir = "/config/branding"
		}
	}
	return &Store{
		dir:       dir,
		cfgCache:  newFileCache(filepath.Join(dir, "branding.yaml"), 5*time.Second),
		cssCache:  newFileCache(filepath.Join(dir, "custom.css"), 5*time.Second),
		iconDir:   dir,
		iconCache: make(map[string]*fileCache),
	}
}

// BrandingConfig reads and returns the decoded branding.yaml, with defaults
// applied when absent.
func (s *Store) BrandingConfig() (BrandingConfig, error) {
	raw, _, err := s.cfgCache.get()
	if err != nil {
		return BrandingConfig{}, err
	}
	bc := BrandingConfig{
		AppName:         "harness",
		ThemeColor:      "#0e1116",
		BackgroundColor: "#0e1116",
	}
	if raw != nil {
		if err := yaml.Unmarshal(raw, &bc); err != nil {
			return BrandingConfig{}, fmt.Errorf("parse branding.yaml: %w", err)
		}
	}
	if bc.AppName == "" {
		bc.AppName = "harness"
	}
	if bc.ShortName == "" {
		bc.ShortName = bc.AppName
	}
	return bc, nil
}

// AppConfig builds the frontend-facing config.
func (s *Store) AppConfig() (AppConfig, error) {
	bc, err := s.BrandingConfig()
	if err != nil {
		return AppConfig{}, err
	}
	cfg := AppConfig{
		AppName:      bc.AppName,
		IconURL:      "/api/branding/icon.svg",
		CustomCSSURL: "/api/branding/custom.css",
		Features:     bc.Features,
	}
	// OIDC info is read from env (a deployment concern, not branding yaml).
	if issuer, err := config.String("OIDC_ISSUER"); err == nil && issuer != "" {
		realm, _ := config.String("OIDC_REALM")
		cfg.OIDC = &OIDCInfo{Issuer: issuer, Realm: realm}
	}
	if cfg.ImageOrigins, err = imageOrigins(); err != nil {
		return AppConfig{}, err
	}
	if cfg.Features == nil {
		cfg.Features = map[string]bool{}
	}
	return cfg, nil
}

// defaultImageOrigin is the reference deployment's attachments store (Backblaze B2), so presigned
// render URLs render inline out of the box.
const defaultImageOrigin = "https://s3.eu-central-003.backblazeb2.com"

// imageOrigins reads HARNESS_IMAGE_ORIGINS (comma-separated HTTP(S) origins). Unset, it defaults to
// the reference B2 origin plus the origin of HARNESS_S3_ENDPOINT when attachments are configured, so
// presigned render URLs always render. Setting the variable replaces the default: the operator then
// owns the whole list and must include their attachments origin. Entries must be bare origins; a
// malformed entry is an error rather than a silently widened or narrowed allowlist.
func imageOrigins() ([]string, error) {
	raw, err := config.String("IMAGE_ORIGINS")
	if err != nil {
		return nil, err
	}
	var entries []string
	if strings.TrimSpace(raw) == "" {
		entries = []string{defaultImageOrigin}
		if endpoint, err := config.String("S3_ENDPOINT"); err == nil && endpoint != "" {
			entries = append(entries, endpoint)
		}
	} else {
		entries = strings.Split(raw, ",")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		u, err := url.Parse(entry)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("HARNESS_IMAGE_ORIGINS entries must be HTTP(S) origins, got %q", entry)
		}
		origin := u.Scheme + "://" + u.Host
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out, nil
}

// CSS returns custom.css content, its ETag, and whether it exists.
func (s *Store) CSS() ([]byte, string, error) {
	return s.cssCache.get()
}

// iconCacheFor returns or creates a fileCache for the given icon filename.
func (s *Store) iconCacheFor(name string) *fileCache {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.iconCache[name]; ok {
		return c
	}
	c := newFileCache(filepath.Join(s.iconDir, name), 60*time.Second)
	s.iconCache[name] = c
	return c
}

// Icon returns the icon file content, its ETag, and whether the file exists.
func (s *Store) Icon(name string) ([]byte, string, error) {
	return s.iconCacheFor(name).get()
}
