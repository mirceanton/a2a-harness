package credentials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

// newPool returns a pool on a schema of its own (migrated, dropped with the test).
func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("harness_t24_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newUser(t *testing.T, pool *pgxpool.Pool, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (keycloak_subject) VALUES ($1) RETURNING id`, name+"-"+uuid.NewString()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// provider is a mock GitHub: /user (token check), /token (code exchange and refresh) and a way to mint codes
// the way the authorize step would.
type provider struct {
	srv *httptest.Server

	mu         sync.Mutex
	accounts   map[string]string // access token -> login
	refresh    map[string]string // refresh token -> login
	codes      map[string]codeGrant
	userStatus int // forced /user status (0 = normal)
	expiresIn  int
	appStyle   bool // answers like a GitHub App: expiring user tokens, rotating refresh tokens, no scopes
	n          int
	exchanges  []url.Values
}

type codeGrant struct{ challenge, login string }

func newProvider(t *testing.T) *provider {
	t.Helper()
	p := &provider{accounts: map[string]string{}, refresh: map[string]string{}, codes: map[string]codeGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/user", p.user)
	mux.HandleFunc("/token", p.token)
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *provider) user(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.userStatus != 0 {
		w.WriteHeader(p.userStatus)
		return
	}
	login, ok := p.accounts[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !p.appStyle {
		w.Header().Set("X-OAuth-Scopes", "repo, read:org")
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"login": login})
}

func (p *provider) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = r.ParseForm()
	p.exchanges = append(p.exchanges, r.PostForm)
	reply := func(v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "csecret" {
		reply(map[string]any{"error": "incorrect_client_credentials"})
		return
	}
	var login string
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g, ok := p.codes[r.PostForm.Get("code")]
		delete(p.codes, r.PostForm.Get("code")) // one use
		if !ok {
			reply(map[string]any{"error": "bad_verification_code", "error_description": "the code passed is incorrect"})
			return
		}
		if g.challenge != "" {
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
				reply(map[string]any{"error": "invalid_grant"})
				return
			}
		}
		login = g.login
	case "refresh_token":
		l, ok := p.refresh[r.PostForm.Get("refresh_token")]
		if !ok {
			reply(map[string]any{"error": "bad_refresh_token", "error_description": "The refresh token passed is incorrect or expired."})
			return
		}
		if p.appStyle {
			delete(p.refresh, r.PostForm.Get("refresh_token")) // GitHub Apps rotate the refresh token on every use
		}
		login = l
	default:
		reply(map[string]any{"error": "unsupported_grant_type"})
		return
	}
	p.n++
	access, refresh := fmt.Sprintf("gho_access_%d", p.n), fmt.Sprintf("ghr_refresh_%d", p.n)
	p.accounts[access], p.refresh[refresh] = login, login
	out := map[string]any{"access_token": access, "token_type": "bearer", "scope": "repo,read:org", "refresh_token": refresh}
	if p.expiresIn > 0 {
		out["expires_in"] = p.expiresIn
	}
	if p.appStyle {
		out["scope"], out["refresh_token_expires_in"] = "", 15811200
	}
	reply(out)
}

// addToken makes a token valid at /user.
func (p *provider) addToken(tok, login string) { p.mu.Lock(); p.accounts[tok] = login; p.mu.Unlock() }
func (p *provider) revoke(tok string)          { p.mu.Lock(); delete(p.accounts, tok); p.mu.Unlock() }
func (p *provider) setUserStatus(s int)        { p.mu.Lock(); p.userStatus = s; p.mu.Unlock() }
func (p *provider) mintCode(code, challenge, login string) {
	p.mu.Lock()
	p.codes[code] = codeGrant{challenge, login}
	p.mu.Unlock()
}

// fixture is a service wired to a mock provider, a test clock and a captured log.
type fixture struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *Service
	p    *provider
	log  *bytes.Buffer
	keys string
	now  time.Time
	mu   sync.Mutex
}

func (f *fixture) clock() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func catalogYAML(base string) string {
	return strings.NewReplacer("https://github.com/login/oauth/authorize", base+"/authorize",
		"https://github.com/login/oauth/access_token", base+"/token", "https://api.github.com/user", base+"/user",
		"https://grafana.example/api/user", base+"/user").Replace(githubYAML)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, pool: newPool(t), p: newProvider(t), log: &bytes.Buffer{}, keys: key(t), now: time.Now()}
	cat, err := ParseCatalog([]byte(catalogYAML(f.p.srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	cat.apps[0].clientID, cat.apps[0].clientSecret = "cid", "csecret" // github
	ring, err := NewKeyring(f.keys)
	if err != nil {
		t.Fatal(err)
	}
	f.svc = New(Config{Pool: f.pool, Keys: ring, Catalog: cat, PublicURL: "https://harness.test", Now: f.clock,
		Logger: slog.New(slog.NewTextHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	return f
}
