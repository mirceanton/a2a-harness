package icons

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
)

type stubLookup struct {
	entries map[string]catalog.Entry
	err     error
}

func (s stubLookup) Lookup(_ context.Context, name string) (catalog.Entry, error) {
	if s.err != nil {
		return catalog.Entry{}, s.err
	}
	e, ok := s.entries[name]
	if !ok {
		return catalog.Entry{}, catalog.ErrNotFound
	}
	return e, nil
}

type stubCards struct {
	card *sdk.AgentCard
	err  error
	hits int
}

func (s *stubCards) FetchCard(context.Context, a2a.AgentRef, a2a.TokenSource) (*sdk.AgentCard, error) {
	s.hits++
	return s.card, s.err
}

func testTokens(context.Context) (string, error) { return "user-token", nil }

func newTestService(t *testing.T, lookup Lookup, cards catalog.CardFetcher, tokens a2a.TokenSource, f *fetcher) *Service {
	t.Helper()
	svc := NewService(lookup, cards, tokens, Config{
		Logger:       slog.New(slog.DiscardHandler),
		FetchTimeout: 2 * time.Second,
	})
	if f != nil {
		svc.fetch = f
	}
	return svc
}

func getIcon(t *testing.T, svc *Service, name string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("GET /api/agents/{name}/icon", svc.Handler())
	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+name+"/icon", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func wantOK(t *testing.T, rec *httptest.ResponseRecorder, ct string, body []byte) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %.80q)", rec.Code, rec.Body.Bytes())
	}
	if got := rec.Header().Get("Content-Type"); got != ct {
		t.Fatalf("content type = %q, want %q", got, ct)
	}
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Fatalf("cache control = %q", got)
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatal("missing ETag")
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("nosniff = %q", got)
	}
	if body != nil && rec.Body.String() != string(body) {
		t.Fatalf("body = %.80q, want %.80q", rec.Body.Bytes(), body)
	}
}

func entry(name string) catalog.Entry {
	words := strings.Split(name, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return catalog.Entry{
		Ref: a2a.AgentRef{Namespace: "ai-agents", Name: name}, Name: name,
		DisplayName: strings.Join(words, " "),
	}
}

func TestCardIconSource(t *testing.T) {
	is := newIconServer(t, pngHandler, 2*time.Second)
	cards := &stubCards{card: &sdk.AgentCard{IconURL: is.url("/icon.png")}}
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}, cards, testTokens, is.f)

	rec := getIcon(t, svc, "homelab-team", nil)
	wantOK(t, rec, "image/png", pngBytes)

	// Cached: the icon host is hit once.
	rec2 := getIcon(t, svc, "homelab-team", nil)
	wantOK(t, rec2, "image/png", pngBytes)
	if cards.hits != 1 {
		t.Fatalf("card fetches = %d, want 1 (resolution cached)", cards.hits)
	}

	// Conditional request: 304 with no body.
	rec3 := getIcon(t, svc, "homelab-team", map[string]string{"If-None-Match": rec.Header().Get("ETag")})
	if rec3.Code != http.StatusNotModified || rec3.Body.Len() != 0 {
		t.Fatalf("conditional GET = %d body %d, want 304 empty", rec3.Code, rec3.Body.Len())
	}
	// A wrong ETag gets the full body.
	rec4 := getIcon(t, svc, "homelab-team", map[string]string{"If-None-Match": `"nope"`})
	wantOK(t, rec4, "image/png", pngBytes)
}

func TestCardIconWinsOverAnnotation(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/annotation.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("annotation"))
			return
		}
		pngHandler(w, r)
	}, 2*time.Second)
	e := entry("homelab-team")
	e.AnnotationIconURL = is.url("/annotation.png")
	cards := &stubCards{card: &sdk.AgentCard{IconURL: is.url("/card.png")}}
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}, cards, testTokens, is.f)
	wantOK(t, getIcon(t, svc, "homelab-team", nil), "image/png", pngBytes)
}

func TestAnnotationHTTPSSource(t *testing.T) {
	is := newIconServer(t, pngHandler, 2*time.Second)
	e := entry("truenas-agent")
	e.AnnotationIconURL = is.url("/icon.png")
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"truenas-agent": e}}, nil, nil, is.f)
	wantOK(t, getIcon(t, svc, "truenas-agent", nil), "image/png", pngBytes)
}

func TestAnnotationDataURLs(t *testing.T) {
	e := entry("truenas-agent")
	e.AnnotationIconURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"truenas-agent": e}}, nil, nil, nil)
	wantOK(t, getIcon(t, svc, "truenas-agent", nil), "image/png", pngBytes)

	svg := `<svg xmlns="http://www.w3.org/2000/svg"><rect width="8" height="8"/></svg>`
	e.AnnotationIconURL = "data:image/svg+xml," + url.PathEscape(svg)
	svc = newTestService(t, stubLookup{entries: map[string]catalog.Entry{"truenas-agent": e}}, nil, nil, nil)
	rec := getIcon(t, svc, "truenas-agent", nil)
	wantOK(t, rec, "image/svg+xml", []byte(svg))
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'; style-src 'unsafe-inline'" {
		t.Fatalf("SVG CSP = %q", got)
	}
}

func TestInitialsFallback(t *testing.T) {
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}, nil, nil, nil)
	rec := getIcon(t, svc, "homelab-team", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, ">HT</text>") || !strings.Contains(body, `fill="#3b2a66"`) {
		t.Fatalf("want the golden HT tile, got %s", body)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/svg+xml" {
		t.Fatalf("content type = %q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'; style-src 'unsafe-inline'" {
		t.Fatalf("SVG CSP = %q", got)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
}

// TestDownAgentStillGetsAnIcon is the T12 "Done when": every remote failure
// falls back to initials instead of erroring.
func TestDownAgentStillGetsAnIcon(t *testing.T) {
	t.Run("icon-host-down", func(t *testing.T) {
		is := newIconServer(t, pngHandler, 2*time.Second)
		e := entry("homelab-team")
		e.AnnotationIconURL = is.url("/icon.png")
		svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}, nil, nil, is.f)
		is.srv.Close() // the icon host goes down
		rec := getIcon(t, svc, "homelab-team", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ">HT</text>") {
			t.Fatalf("down host must serve initials: %d %.80q", rec.Code, rec.Body.Bytes())
		}
		// The failure is remembered briefly: still initials, no hang.
		rec2 := getIcon(t, svc, "homelab-team", nil)
		if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), ">HT</text>") {
			t.Fatalf("second request: %d %.80q", rec2.Code, rec2.Body.Bytes())
		}
	})
	t.Run("card-fetch-fails", func(t *testing.T) {
		is := newIconServer(t, pngHandler, 2*time.Second)
		e := entry("homelab-team")
		e.AnnotationIconURL = is.url("/icon.png")
		cards := &stubCards{err: errors.New("agent unreachable")}
		svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}, cards, testTokens, is.f)
		wantOK(t, getIcon(t, svc, "homelab-team", nil), "image/png", pngBytes) // annotation still works
	})
	t.Run("card-fetch-fails-no-annotation", func(t *testing.T) {
		cards := &stubCards{err: errors.New("agent unreachable")}
		svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}, cards, testTokens, nil)
		rec := getIcon(t, svc, "homelab-team", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ">HT</text>") {
			t.Fatalf("want initials: %d %.80q", rec.Code, rec.Body.Bytes())
		}
	})
}

func TestUnknownAndHiddenAgentsAre404(t *testing.T) {
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{}}, nil, nil, nil)
	if rec := getIcon(t, svc, "no-such-agent", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown agent = %d, want 404", rec.Code)
	}
	// Hidden agents never come back from catalog.Lookup: same ErrNotFound.
	svc = newTestService(t, stubLookup{entries: map[string]catalog.Entry{"generic-chat": entry("generic-chat")}}, nil, nil, nil)
	if rec := getIcon(t, svc, "generic-chat", nil); rec.Code != http.StatusOK {
		t.Fatalf("visible agent = %d, want 200", rec.Code)
	}
}

func TestCatalogUnavailableIs503(t *testing.T) {
	svc := newTestService(t, stubLookup{err: errors.New("cluster unreachable")}, nil, nil, nil)
	if rec := getIcon(t, svc, "homelab-team", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("catalog failure = %d, want 503", rec.Code)
	}
}

func TestInvalidAnnotationSchemesFallBack(t *testing.T) {
	for _, u := range []string{"http://example.com/icon.png", "javascript:alert(1)", "ftp://example.com/icon.png", "data:text/html,hi"} {
		e := entry("homelab-team")
		e.AnnotationIconURL = u
		svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}, nil, nil, nil)
		rec := getIcon(t, svc, "homelab-team", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ">HT</text>") {
			t.Fatalf("annotation %q must fall back to initials: %d %.80q", u, rec.Code, rec.Body.Bytes())
		}
	}
}

func TestCardIconMustBeHTTPS(t *testing.T) {
	cards := &stubCards{card: &sdk.AgentCard{IconURL: "http://example.com/icon.png"}}
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}, cards, testTokens, nil)
	rec := getIcon(t, svc, "homelab-team", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ">HT</text>") {
		t.Fatalf("http card icon must fall back to initials: %d %.80q", rec.Code, rec.Body.Bytes())
	}
}

func TestMethodNotAllowed(t *testing.T) {
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": entry("homelab-team")}}, nil, nil, nil)
	mux := http.NewServeMux()
	mux.Handle("GET /api/agents/{name}/icon", svc.Handler())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/agents/homelab-team/icon", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d, want 405", rec.Code)
	}
}

func TestInitialsUseTheDisplayName(t *testing.T) {
	e := entry("homelab-team")
	e.DisplayName = "Homelab Crew" // explicit display name: letters follow it
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}, nil, nil, nil)
	rec := getIcon(t, svc, "homelab-team", nil)
	if !strings.Contains(rec.Body.String(), ">HC</text>") {
		t.Fatalf("want letters from the display name, got %s", rec.Body.String())
	}
}

func TestETagStableAndDistinct(t *testing.T) {
	svc := newTestService(t, stubLookup{entries: map[string]catalog.Entry{
		"homelab-team":  entry("homelab-team"),
		"truenas-agent": entry("truenas-agent"),
	}}, nil, nil, nil)
	a := getIcon(t, svc, "homelab-team", nil).Header().Get("ETag")
	b := getIcon(t, svc, "homelab-team", nil).Header().Get("ETag")
	c := getIcon(t, svc, "truenas-agent", nil).Header().Get("ETag")
	if a == "" || a != b {
		t.Fatalf("initials ETag must be stable: %q vs %q", a, b)
	}
	if a == c {
		t.Fatal("different tiles must have different ETags")
	}
}

func TestByteCacheEviction(t *testing.T) {
	now := time.Now()
	c := newByteCache(2, time.Hour, time.Now)
	c.put(cacheEntry{key: "a", data: []byte("1"), at: now})
	c.put(cacheEntry{key: "b", data: []byte("2"), at: now})
	c.put(cacheEntry{key: "c", data: []byte("3"), at: now})
	if _, ok := c.get("a"); ok {
		t.Fatal("LRU entry must be evicted")
	}
	if e, ok := c.get("c"); !ok || string(e.data) != "3" {
		t.Fatal("newest entry must survive")
	}
}

func TestByteCacheTTLAndFallbackExpiry(t *testing.T) {
	now := time.Now()
	clock := func() time.Time { return now }
	c := newByteCache(8, time.Hour, clock)
	c.put(cacheEntry{key: "ok", data: []byte("x"), at: now})
	c.put(cacheEntry{key: "down", at: now, fallback: true})
	now = now.Add(6 * time.Minute) // fallback TTL is ttl/10
	if _, ok := c.get("ok"); !ok {
		t.Fatal("fresh icon must survive")
	}
	if _, ok := c.get("down"); ok {
		t.Fatal("fallback must expire sooner so a recovered host is retried")
	}
	now = now.Add(2 * time.Hour)
	if _, ok := c.get("ok"); ok {
		t.Fatal("icon must expire after the TTL")
	}
}

func TestIconCacheKeyedBySourceURL(t *testing.T) {
	hits := 0
	is := newIconServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(r.URL.Path))
	}, 2*time.Second)
	e := entry("homelab-team")
	e.AnnotationIconURL = is.url("/one.png")
	lookup := stubLookup{entries: map[string]catalog.Entry{"homelab-team": e}}
	svc := newTestService(t, lookup, nil, nil, is.f)
	wantOK(t, getIcon(t, svc, "homelab-team", nil), "image/png", []byte("/one.png"))

	e.AnnotationIconURL = is.url("/two.png") // annotation changed
	lookup.entries["homelab-team"] = e
	svc.cfg.Now = func() time.Time { return time.Now().Add(2 * time.Minute) } // past the resolve TTL
	wantOK(t, getIcon(t, svc, "homelab-team", nil), "image/png", []byte("/two.png"))
	if hits != 2 {
		t.Fatalf("hits = %d, want 2 (new source URL is a new cache key)", hits)
	}
}
