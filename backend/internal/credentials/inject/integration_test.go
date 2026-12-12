package inject

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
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
	schema := fmt.Sprintf("harness_t25_%d", time.Now().UnixNano())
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

// provider is a mock upstream: /user accepts the tokens in valid and counts the calls.
type provider struct {
	srv   *httptest.Server
	mu    sync.Mutex
	valid map[string]bool
	calls atomic.Int32
}

func newProvider(t *testing.T) *provider {
	p := &provider{valid: map[string]bool{}}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.calls.Add(1)
		p.mu.Lock()
		ok := p.valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
		p.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"login":"octo"}`))
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *provider) set(tok string, valid bool) { p.mu.Lock(); p.valid[tok] = valid; p.mu.Unlock() }

type env struct {
	pool *pgxpool.Pool
	svc  *credentials.Service
	hook http.Handler
	p    *provider
	log  *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{pool: newPool(t), p: newProvider(t), log: &bytes.Buffer{}}
	cat, err := credentials.ParseCatalog([]byte(fmt.Sprintf(`
apps:
  - id: echo-app
    name: Echo
    credentialType: TOKEN
    mcpServers: [echo]
    test: {url: %q}
`, e.p.srv.URL)))
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	ring, err := credentials.NewKeyring(base64.StdEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(e.log, nil))
	e.svc = credentials.New(credentials.Config{Pool: e.pool, Keys: ring, Catalog: cat, Logger: log})
	hook, err := New(Config{Store: e.svc, Users: DBUsers{Queries: db.New(e.pool)}, Secret: testSecret, PublicURL: "https://h.example", Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	e.hook = hook.Handler()
	return e
}

func (e *env) user(t *testing.T, subject string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (keycloak_subject) VALUES ($1) RETURNING id`, subject).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) check(sub string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/check/echo", nil)
	req.Header.Set(headerSecret, testSecret)
	req.Header.Set(headerSub, sub)
	rec := httptest.NewRecorder()
	e.hook.ServeHTTP(rec, req)
	return rec
}

func TestHookAgainstTheRealStore(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice, bob := e.user(t, "kc-alice"), e.user(t, "kc-bob")
	e.p.set("tok-alice", true)
	e.p.set("tok-bob", true)

	if rec := e.check("kc-alice"); rec.Code != http.StatusForbidden || rec.Header().Get(HeaderError) != "not_connected" {
		t.Fatalf("before connecting: %d", rec.Code)
	}
	for u, tok := range map[uuid.UUID]string{alice: "tok-alice", bob: "tok-bob"} {
		if _, err := e.svc.SaveToken(ctx, u, "echo-app", tok, false); err != nil {
			t.Fatal(err)
		}
	}
	// Each user gets their own token, selected by the Keycloak subject.
	for sub, want := range map[string]string{"kc-alice": "Bearer tok-alice", "kc-bob": "Bearer tok-bob"} {
		rec := e.check(sub)
		if rec.Code != http.StatusOK || rec.Header().Get("Authorization") != want || rec.Header().Get(HeaderCacheTTL) != "30s" {
			t.Errorf("%s: %d %v", sub, rec.Code, rec.Header())
		}
	}
	if rec := e.check("kc-nobody"); rec.Code != http.StatusForbidden || rec.Header().Get("Authorization") != "" {
		t.Errorf("a subject without an account: %d", rec.Code)
	}

	// Expired and removed users are refused with the connect URL.
	if err := e.svc.MarkExpired(ctx, alice, "echo-app"); err != nil {
		t.Fatal(err)
	}
	rec := e.check("kc-alice")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"reason":"expired"`) || !strings.Contains(rec.Body.String(), "https://h.example/profile/apps?connect=echo-app") {
		t.Errorf("expired: %d %s", rec.Code, rec.Body)
	}
	if err := e.svc.Remove(ctx, bob, "echo-app"); err != nil {
		t.Fatal(err)
	}
	if rec := e.check("kc-bob"); rec.Code != http.StatusForbidden {
		t.Errorf("removed: %d", rec.Code)
	}

	// A database outage is a 500, never a grant.
	e.pool.Close()
	rec = e.check("kc-alice")
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Authorization") != "" {
		t.Errorf("outage: %d %v", rec.Code, rec.Header())
	}
	if strings.Contains(e.log.String(), "tok-alice") || strings.Contains(e.log.String(), "tok-bob") {
		t.Error("a token reached the log")
	}
}

func upstream401(server string) *harnessv1.ChatError {
	return &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED, AppId: server}
}

func TestUpstream401ReportMarksExpiredOnlyWhenTheProviderAgrees(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice := e.user(t, "kc-alice")
	e.p.set("tok", true)
	if _, err := e.svc.SaveToken(ctx, alice, "echo-app", "tok", false); err != nil {
		t.Fatal(err)
	}
	rep := NewReporter(e.svc, nil)
	state := func() credentials.State {
		_, st, err := e.svc.TokenFor(ctx, alice, "echo")
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	probes := func() int32 { return e.p.calls.Load() }
	base := probes()

	// Other errors, a model-route 401 (no server) and unknown servers cost nothing.
	rep.OnChatError(ctx, alice, &harnessv1.ChatError{Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED, AppId: "echo"})
	rep.OnChatError(ctx, alice, upstream401(""))
	rep.OnChatError(ctx, alice, upstream401("not-a-server"))
	rep.Wait()
	if probes() != base || state() != credentials.StateConnected {
		t.Fatalf("ignored reports probed the provider (%d calls)", probes()-base)
	}

	// The gateway rejected the agent's token, not the user's: the provider still accepts it, nothing changes.
	rep.OnChatError(ctx, alice, upstream401("echo"))
	rep.Wait()
	if probes() != base+1 || state() != credentials.StateConnected {
		t.Fatalf("a false report changed the state (probes %d)", probes()-base)
	}

	// The token was really revoked. Reports for the same user and app are checked at most once a minute.
	e.p.set("tok", false)
	rep.OnChatError(ctx, alice, upstream401("echo"))
	rep.Wait()
	if probes() != base+1 || state() != credentials.StateConnected {
		t.Fatal("a second report within the minute was checked again")
	}
	now := time.Now().Add(2 * time.Minute)
	rep.now = func() time.Time { return now }
	rep.OnChatError(ctx, alice, upstream401("echo")) // also accepts the app id form
	rep.Wait()
	if state() != credentials.StateExpired {
		t.Fatal("the revoked token was not marked Expired")
	}
	if rec := e.check("kc-alice"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "expired") {
		t.Errorf("hook after expiry: %d %s", rec.Code, rec.Body)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action='connected_app.expire'`).Scan(&n)
	if n != 1 {
		t.Errorf("expire audit entries = %d", n)
	}
}
