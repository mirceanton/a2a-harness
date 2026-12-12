package inject

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

const testSecret = "hook-secret-value"

const catalogYAML = `
apps:
  - id: github
    name: GitHub
    credentialType: TOKEN
    mcpServers: [github]
    test: {url: "http://127.0.0.1:1/user"}
  - id: legacy
    credentialType: TOKEN
    mcpServers: [legacy]
    authScheme: token
    test: {url: "http://127.0.0.1:1/user"}
`

func testCatalog(t *testing.T) *credentials.Catalog {
	t.Helper()
	c, err := credentials.ParseCatalog([]byte(catalogYAML))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type fakeStore struct {
	cat   *credentials.Catalog
	token string
	state credentials.State
	err   error
	panic bool
	calls []struct {
		user   uuid.UUID
		server string
	}
}

func (f *fakeStore) Catalog() *credentials.Catalog { return f.cat }
func (f *fakeStore) TokenFor(_ context.Context, user uuid.UUID, server string) (string, credentials.State, error) {
	if f.panic {
		panic("boom")
	}
	f.calls = append(f.calls, struct {
		user   uuid.UUID
		server string
	}{user, server})
	return f.token, f.state, f.err
}

type fakeUsers struct {
	id      uuid.UUID
	err     error
	subject string
}

func (f *fakeUsers) UserID(_ context.Context, subject string) (uuid.UUID, error) {
	f.subject = subject
	return f.id, f.err
}

type rig struct {
	store *fakeStore
	users *fakeUsers
	cfg   Config
	log   *bytes.Buffer
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{store: &fakeStore{cat: testCatalog(t), token: "ghp_TOKEN", state: credentials.StateConnected},
		users: &fakeUsers{id: uuid.New()}, log: &bytes.Buffer{}}
	r.cfg = Config{Store: r.store, Users: r.users, Secret: testSecret, PublicURL: "https://h.example", CacheTTL: 30 * time.Second,
		Logger: slog.New(slog.NewTextHandler(r.log, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	return r
}

func (r *rig) do(t *testing.T, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	hook, err := New(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set(headerSecret, testSecret)
	req.Header.Set(headerSub, "kc-subject-1")
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	hook.Handler().ServeHTTP(rec, req)
	return rec
}

func body(t *testing.T, rec *httptest.ResponseRecorder) map[string]string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return m
}

func TestSharedSecret(t *testing.T) {
	r := newRig(t)
	for name, secret := range map[string]string{"missing": "-", "wrong": "nope", "prefix": testSecret[:5], "longer": testSecret + "x", "empty": ""} {
		h := map[string]string{headerSecret: secret}
		if secret == "-" {
			h[headerSecret] = ""
		}
		rec := r.do(t, http.MethodPost, "/check/github", h)
		if rec.Code != http.StatusUnauthorized || rec.Body.Len() != 0 || rec.Header().Get("Authorization") != "" {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Body.String())
		}
	}
	if len(r.store.calls) != 0 {
		t.Error("the store was consulted without the secret")
	}
	if _, err := New(Config{Store: r.store, Users: r.users}); err == nil {
		t.Error("a hook without a secret was built")
	}
}

func TestConnectedGrantsAuthorizationAndTTL(t *testing.T) {
	r := newRig(t)
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} { // MCP calls, stream, session end
		rec := r.do(t, method, "/check/github", map[string]string{headerMethod: "tools/call", headerTool: "get_me", headerAzp: "agent", headerAct: "agent"})
		if rec.Code != http.StatusOK || rec.Header().Get("Authorization") != "Bearer ghp_TOKEN" || rec.Header().Get(HeaderCacheTTL) != "30s" || rec.Header().Get(HeaderError) != "" {
			t.Fatalf("%s: %d %v", method, rec.Code, rec.Header())
		}
		if got := body(t, rec); len(got) != 0 {
			t.Errorf("body = %v", got)
		}
	}
	if r.users.subject != "kc-subject-1" || r.store.calls[0].user != r.users.id || r.store.calls[0].server != "github" {
		t.Errorf("lookup used %q / %+v", r.users.subject, r.store.calls[0])
	}
	// The app's scheme is used.
	if rec := r.do(t, http.MethodPost, "/check/legacy", nil); rec.Header().Get("Authorization") != "token ghp_TOKEN" {
		t.Errorf("scheme: %q", rec.Header().Get("Authorization"))
	}
	if strings.Contains(r.log.String(), "ghp_TOKEN") {
		t.Error("the token reached the log")
	}
}

func TestCacheTTLIsCapped(t *testing.T) {
	for configured, want := range map[time.Duration]string{0: "30s", 5 * time.Minute: "30s", 10 * time.Second: "10s"} {
		r := newRig(t)
		r.cfg.CacheTTL = configured
		if got := r.do(t, http.MethodPost, "/check/github", nil).Header().Get(HeaderCacheTTL); got != want {
			t.Errorf("ttl %v -> %q, want %q", configured, got, want)
		}
	}
}

func TestNotConnectedAndExpiredAreRefused(t *testing.T) {
	for state, reason := range map[credentials.State]string{credentials.StateNotConnected: "not_connected", credentials.StateExpired: "expired"} {
		r := newRig(t)
		r.store.state, r.store.token = state, ""
		rec := r.do(t, http.MethodPost, "/check/github", nil)
		b := body(t, rec)
		if rec.Code != http.StatusForbidden || rec.Header().Get(HeaderError) != "not_connected" || rec.Header().Get(HeaderCacheTTL) != "0s" || rec.Header().Get("Authorization") != "" {
			t.Fatalf("%v: %d %v", state, rec.Code, rec.Header())
		}
		if b["error"] != "not_connected" || b["reason"] != reason || b["server"] != "github" || b["app"] != "github" || b["connect_url"] != "https://h.example/profile/apps?connect=github" {
			t.Errorf("%v body = %v", state, b)
		}
	}
}

func TestNeverGrantsWithoutAToken(t *testing.T) {
	r := newRig(t)
	r.store.token = "" // a store bug: Connected without a token
	if rec := r.do(t, http.MethodPost, "/check/github", nil); rec.Code == http.StatusOK || rec.Header().Get("Authorization") != "" {
		t.Errorf("granted without a token: %d", rec.Code)
	}
}

func TestStoreOutageIs500(t *testing.T) {
	cases := map[string]func(*rig){
		"store error": func(r *rig) { r.store.err = errors.New("connection refused") },
		"user lookup": func(r *rig) { r.users.err = errors.New("db down") },
		"store panic": func(r *rig) { r.store.panic = true },
	}
	for name, setup := range cases {
		r := newRig(t)
		setup(r)
		rec := r.do(t, http.MethodPost, "/check/github", nil)
		if rec.Code != http.StatusInternalServerError || rec.Header().Get("Authorization") != "" || rec.Header().Get(HeaderCacheTTL) != "0s" {
			t.Errorf("%s: %d %v", name, rec.Code, rec.Header())
		}
	}
}

func TestUserMapping(t *testing.T) {
	r := newRig(t)
	r.users.err = ErrNoUser // never signed in to harness: cannot have credentials
	rec := r.do(t, http.MethodPost, "/check/github", nil)
	if rec.Code != http.StatusForbidden || rec.Header().Get(HeaderError) != "not_connected" {
		t.Errorf("unknown subject: %d", rec.Code)
	}
	if len(r.store.calls) != 0 {
		t.Error("TokenFor ran for an unknown user")
	}
	if rec := r.do(t, http.MethodPost, "/check/github", map[string]string{headerSub: ""}); rec.Code != http.StatusBadRequest {
		t.Errorf("no subject: %d", rec.Code)
	}
}

func TestUnknownServerAndModeMismatch(t *testing.T) {
	r := newRig(t)
	if rec := r.do(t, http.MethodPost, "/check/nope", nil); rec.Code != http.StatusNotFound || body(t, rec)["error"] != "unknown_server" || rec.Header().Get(HeaderCacheTTL) != "0s" {
		t.Errorf("unknown server: %d %s", rec.Code, rec.Body)
	}
	r.cfg.Modes = func(context.Context) (map[string]string, error) {
		return map[string]string{"github": "agent", "legacy": "user"}, nil
	}
	if rec := r.do(t, http.MethodPost, "/check/github", nil); rec.Code != http.StatusNotFound || body(t, rec)["error"] != "not_user_mode" {
		t.Errorf("agent-mode server: %d %s", rec.Code, rec.Body)
	}
	if rec := r.do(t, http.MethodPost, "/check/legacy", nil); rec.Code != http.StatusOK {
		t.Errorf("user-mode server: %d", rec.Code)
	}
	// A server the gateway config does not mention, or an unreadable config, does not block a user-mode lookup.
	r.cfg.Modes = func(context.Context) (map[string]string, error) { return map[string]string{}, nil }
	if rec := r.do(t, http.MethodPost, "/check/github", nil); rec.Code != http.StatusOK {
		t.Errorf("server absent from modes: %d", rec.Code)
	}
	r.cfg.Modes = func(context.Context) (map[string]string, error) { return nil, errors.New("no cluster") }
	if rec := r.do(t, http.MethodPost, "/check/github", nil); rec.Code != http.StatusOK {
		t.Errorf("modes unavailable: %d", rec.Code)
	}
}

func TestCheckModes(t *testing.T) {
	cat := testCatalog(t)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	calls := 0
	modes := func(context.Context) (map[string]string, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("cluster not ready")
		}
		return map[string]string{"github": "agent", "other": "user"}, nil
	}
	problems := CheckModes(context.Background(), log, cat, modes, 5, time.Millisecond)
	if calls != 3 || len(problems) != 3 {
		t.Fatalf("calls=%d problems=%v", calls, problems)
	}
	for _, want := range []string{`MCP server \"github\" is in \"agent\"`, `\"legacy\" does not exist`, `\"other\" is in user credential mode`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logs.String())
		}
	}
	// A cluster that never answers is a warning, not a failure.
	logs.Reset()
	if p := CheckModes(context.Background(), log, cat, func(context.Context) (map[string]string, error) { return nil, errors.New("x") }, 2, time.Millisecond); p != nil || !strings.Contains(logs.String(), "could not read") {
		t.Errorf("unreadable: %v %s", p, logs.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p := CheckModes(ctx, log, cat, func(context.Context) (map[string]string, error) { return nil, errors.New("x") }, 5, time.Hour); p != nil {
		t.Error("cancelled check returned problems")
	}
}
