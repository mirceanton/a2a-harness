// Package icons serves GET /api/agents/{name}/icon: the agent card's iconUrl,
// else the harness.mirceanton.com/icon-url annotation on the Agent CRD (S4),
// else generated initials on a name-derived colour (the mockup avatar tiles).
// Remote fetches are SSRF-guarded and cached; any fetch failure falls back to
// initials, so an agent that is down still gets an icon.
//
// The route lives under /api/, so the server wraps it with the registry
// middleware (T05's anonymous-safe session middleware) automatically; the
// composition root additionally wraps it with auth.Require so only signed-in
// users fetch icons (see module.go).
package icons

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
)

// Lookup resolves a catalog name to a visible agent; catalog.Catalog
// implements it (hidden and unknown names yield catalog.ErrNotFound).
type Lookup interface {
	Lookup(ctx context.Context, name string) (catalog.Entry, error)
}

// Config tunes the service.
type Config struct {
	CacheTTL        time.Duration // fetched bytes, default 1h; failures expire 10x sooner
	ResolveTTL      time.Duration // icon-source resolution (bounds card fetches), default 60s
	FetchTimeout    time.Duration // per remote fetch, default 5s
	MaxCacheEntries int           // default 256
	Logger          *slog.Logger
	Now             func() time.Time
}

// Service answers icon requests from the catalog, the card and the annotation.
type Service struct {
	lookup Lookup
	cards  catalog.CardFetcher // optional: card iconUrl support (needs tokens)
	tokens a2a.TokenSource     // optional: T05 supplies auth.AccessToken
	fetch  *fetcher
	cache  *byteCache
	cfg    Config

	mu       sync.Mutex
	resolved map[string]resolvedSource
	group    singleflight.Group
}

type resolvedSource struct {
	url string // "" means initials
	at  time.Time
}

// NewService builds the icon service. cards and tokens may be nil: the card
// source is then skipped (Kagent cards carry no iconUrl today, S4 — it is
// supported for cards that do). lookup is required.
func NewService(lookup Lookup, cards catalog.CardFetcher, tokens a2a.TokenSource, cfg Config) *Service {
	if cfg.CacheTTL <= 0 {
		cfg.CacheTTL = time.Hour
	}
	if cfg.ResolveTTL <= 0 {
		cfg.ResolveTTL = time.Minute
	}
	if cfg.FetchTimeout <= 0 {
		cfg.FetchTimeout = 5 * time.Second
	}
	if cfg.MaxCacheEntries <= 0 {
		cfg.MaxCacheEntries = 256
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{
		lookup:   lookup,
		cards:    cards,
		tokens:   tokens,
		fetch:    newFetcher(defaultResolve, isPublicIP, cfg.FetchTimeout),
		cache:    newByteCache(cfg.MaxCacheEntries, cfg.CacheTTL, cfg.Now),
		cfg:      cfg,
		resolved: map[string]resolvedSource{},
	}
}

// Handler serves one agent's icon. Register it at GET /api/agents/{name}/icon.
func (s *Service) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" {
			http.NotFound(w, r)
			return
		}
		entry, err := s.lookup.Lookup(r.Context(), name)
		switch {
		case errors.Is(err, catalog.ErrNotFound):
			http.NotFound(w, r) // unknown or hidden agent
			return
		case err != nil:
			http.Error(w, "agents are temporarily unavailable", http.StatusServiceUnavailable)
			return
		}
		data, ct := s.icon(r.Context(), entry)
		serve(w, r, data, ct)
	})
}

// icon returns the bytes and content type for one agent. It never fails:
// every remote error falls back to the initials tile.
func (s *Service) icon(ctx context.Context, e catalog.Entry) ([]byte, string) {
	src := s.source(ctx, e)
	if src == "" {
		return s.initials(e), "image/svg+xml"
	}
	key := e.Name + "\x00" + src
	if hit, ok := s.cache.get(key); ok {
		if hit.fallback {
			return s.initials(e), "image/svg+xml"
		}
		return hit.data, hit.contentType
	}
	var data []byte
	var ct string
	var err error
	if strings.HasPrefix(src, "data:") {
		data, ct, err = decodeDataURL(src)
	} else {
		data, ct, err = s.fetch.fetch(ctx, src)
	}
	if err != nil {
		s.cfg.Logger.Debug("icon unavailable, serving initials", "agent", e.Name, "error", err)
		s.cache.put(cacheEntry{key: key, at: s.cfg.Now(), fallback: true})
		return s.initials(e), "image/svg+xml"
	}
	s.cache.put(cacheEntry{key: key, data: data, contentType: ct, at: s.cfg.Now()})
	return data, ct
}

// source resolves the icon URL chain — card iconUrl, then annotation — with a
// short TTL so card fetches are bounded, and single-flight so concurrent
// requests for one agent resolve once.
func (s *Service) source(ctx context.Context, e catalog.Entry) string {
	s.mu.Lock()
	r, ok := s.resolved[e.Name]
	s.mu.Unlock()
	if ok && s.cfg.Now().Sub(r.at) < s.cfg.ResolveTTL {
		return r.url
	}
	v, _, _ := s.group.Do(e.Name, func() (any, error) {
		url := s.resolve(ctx, e)
		s.mu.Lock()
		s.resolved[e.Name] = resolvedSource{url: url, at: s.cfg.Now()}
		s.mu.Unlock()
		return url, nil
	})
	return v.(string)
}

func (s *Service) resolve(ctx context.Context, e catalog.Entry) string {
	// 1. The card's iconUrl. Kagent v1alpha3 cards never set it (S4); this
	// supports cards that do. A failed card fetch falls through, never fails
	// the icon.
	if s.cards != nil && s.tokens != nil {
		cctx, cancel := context.WithTimeout(ctx, s.cfg.FetchTimeout)
		card, err := s.cards.FetchCard(cctx, e.Ref, s.tokens)
		cancel()
		if err == nil && card != nil && validRemoteURL(card.IconURL) {
			return card.IconURL
		}
	}
	// 2. The CRD annotation: https or an embedded data:image URL.
	if u := e.AnnotationIconURL; u != "" {
		if strings.HasPrefix(u, "data:image/") || validRemoteURL(u) {
			return u
		}
		s.cfg.Logger.Debug("ignoring icon-url annotation: not https or data:image", "agent", e.Name)
	}
	// 3. Initials.
	return ""
}

func (s *Service) initials(e catalog.Entry) []byte {
	displayName := e.DisplayName
	if displayName == "" {
		displayName = e.Name
	}
	letters := initials(displayName)
	if letters == "" {
		letters = "?"
	}
	palette := paletteFor(e.Name)
	return svgTile(letters, palette[0], palette[1], displayName)
}

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf(`"%x"`, sum)
}

func serve(w http.ResponseWriter, r *http.Request, data []byte, ct string) {
	etag := etagOf(data)
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", etag)
	h.Set("X-Content-Type-Options", "nosniff")
	if ct == "image/svg+xml" {
		// SVG is the one servable type that can carry active content.
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	if etagMatch(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(data)
}

func etagMatch(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		p = strings.TrimPrefix(p, "W/")
		if p == etag || p == "*" {
			return true
		}
	}
	return false
}
