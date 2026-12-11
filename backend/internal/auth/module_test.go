package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"golang.org/x/oauth2"
)

type fakeOIDC struct {
	server       *httptest.Server
	key          *rsa.PrivateKey
	nonce        string
	refreshCalls atomic.Int32
	refreshDelay time.Duration
	failRefresh  atomic.Bool
}

func testOIDC(t *testing.T) (*oidc.Provider, func()) {
	fake, provider := newFakeOIDC(t)
	_ = fake
	return provider, fake.server.Close
}

func newFakeOIDC(t *testing.T) (*fakeOIDC, *oidc.Provider) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeOIDC{key: key}
	mux := http.NewServeMux()
	fake.server = httptest.NewServer(mux)
	issuer := fake.server.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
			"end_session_endpoint":     issuer + "/logout",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
		e := big.NewInt(int64(key.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256", "n": n, "e": base64.RawURLEncoding.EncodeToString(e)}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", 400)
			return
		}
		if r.Form.Get("grant_type") == "refresh_token" {
			fake.refreshCalls.Add(1)
			if fake.refreshDelay > 0 {
				time.Sleep(fake.refreshDelay)
			}
			if fake.failRefresh.Load() {
				http.Error(w, "refresh failed", 400)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": jwtUnverified(map[string]any{"realm_access": map[string]any{"roles": []string{"harness-admin"}}}), "token_type": "Bearer", "expires_in": 3600, "refresh_token": "rotated-refresh"})
			return
		}
		if r.Form.Get("code") != "good" || r.Form.Get("code_verifier") == "" {
			http.Error(w, "bad code", 400)
			return
		}
		id := fake.signedIDToken(issuer)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": jwtUnverified(map[string]any{"realm_access": map[string]any{"roles": []string{"harness-admin"}}}), "token_type": "Bearer", "expires_in": 3600, "refresh_token": "refresh-one", "id_token": id})
	})
	p, err := oidc.NewProvider(t.Context(), issuer)
	if err != nil {
		fake.server.Close()
		t.Fatal(err)
	}
	return fake, p
}

func (f *fakeOIDC) signedIDToken(issuer string) string {
	now := time.Now()
	return jwtSigned(f.key, map[string]any{"iss": issuer, "sub": "subject-1", "aud": "harness", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix(), "nonce": f.nonce, "name": "Test User", "email": "test@example.test", "preferred_username": "test-user"})
}
func jwtUnverified(claims any) string {
	b, _ := json.Marshal(claims)
	return "e30." + base64.RawURLEncoding.EncodeToString(b) + ".sig"
}
func jwtSigned(key *rsa.PrivateKey, claims any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestLoginUsesPKCEStateNonceAndLaxEncryptedCookie(t *testing.T) {
	provider, closeProvider := testOIDC(t)
	defer closeProvider()
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	keyring, err := NewKeyring("active", map[string]string{"active": key})
	if err != nil {
		t.Fatal(err)
	}
	state := &serverState{
		settings: Settings{ClientID: "harness", RedirectURL: "https://app.test/api/auth/callback"},
		provider: provider,
		oauth:    oauthConfigForTest(provider, "harness", "https://app.test/api/auth/callback"),
		store:    &Store{keyring: keyring},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/auth/login?return_to=%2Fchat%2Fabc%3Fx%3D1", nil)
	rec := httptest.NewRecorder()
	state.login(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := location.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != "harness" ||
		q.Get("state") == "" || q.Get("nonce") == "" || q.Get("code_challenge") == "" ||
		q.Get("code_challenge_method") != "S256" {
		t.Fatalf("missing OIDC/PKCE parameters: %v", q)
	}
	cookie := rec.Result().Cookies()[0]
	if cookie.Name != loginCookieName || !cookie.Secure || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" ||
		cookie.MaxAge != 600 || strings.Contains(cookie.Value, q.Get("state")) {
		t.Fatalf("unexpected login cookie: %+v", cookie)
	}
	plain, err := keyring.Open(cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	var login loginState
	if err := json.Unmarshal(plain, &login); err != nil {
		t.Fatal(err)
	}
	if login.State != q.Get("state") || login.Nonce != q.Get("nonce") ||
		login.Verifier == "" || login.ReturnTo != "/chat/abc?x=1" {
		t.Fatalf("login cookie does not match redirect: %+v", login)
	}
}

func TestCallbackRejectsBadStateWithoutExchangingCode(t *testing.T) {
	provider, closeProvider := testOIDC(t)
	defer closeProvider()
	keyring, err := NewKeyring("active", map[string]string{"active": base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	state := &serverState{
		settings: Settings{ClientID: "harness", RedirectURL: "https://app.test/api/auth/callback"},
		oauth:    oauthConfigForTest(provider, "harness", "https://app.test/api/auth/callback"),
		store:    &Store{keyring: keyring},
	}
	encrypted, err := keyring.Seal([]byte(`{"state":"expected","nonce":"n","verifier":"v","return_to":"/"}`))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/auth/callback?state=wrong&code=should-not-be-exchanged", nil)
	req.AddCookie(&http.Cookie{Name: loginCookieName, Value: encrypted})
	rec := httptest.NewRecorder()
	state.callback(rec, req)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/?auth_error=1") {
		t.Fatalf("bad state response: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestCallbackHappyPathAndBadNonce(t *testing.T) {
	databaseConn, store := testStore(t)
	fake, provider := newFakeOIDC(t)
	defer fake.server.Close()
	s := testState(provider, store)
	loginRec := httptest.NewRecorder()
	s.login(loginRec, httptest.NewRequest(http.MethodGet, "/api/auth/login?return_to=%2Fchat%2Fwelcome", nil))
	loginCookie := loginRec.Result().Cookies()[0]
	claims, err := store.keyring.Open(loginCookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	var login loginState
	if err = json.Unmarshal(claims, &login); err != nil {
		t.Fatal(err)
	}

	runCallback := func(nonce string) *httptest.ResponseRecorder {
		fake.nonce = nonce
		req := httptest.NewRequest(http.MethodGet, "/api/auth/callback?state="+url.QueryEscape(login.State)+"&code=good", nil)
		req.AddCookie(loginCookie)
		rec := httptest.NewRecorder()
		s.callback(rec, req)
		return rec
	}
	bad := runCallback("wrong-nonce")
	if bad.Header().Get("Location") != "/?auth_error=1" {
		t.Fatalf("bad nonce redirect=%q", bad.Header().Get("Location"))
	}
	// A mismatched nonce must not create either a session or the user row.
	var before int
	if err := databaseConn.Pool.QueryRow(context.Background(), "SELECT count(*) FROM users WHERE keycloak_subject='subject-1'").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if before != 0 {
		t.Fatalf("bad nonce created %d user rows", before)
	}
	var badNonceSessions int
	if err := databaseConn.Pool.QueryRow(context.Background(), `SELECT count(*) FROM sessions s JOIN users u ON u.id=s.user_id WHERE u.keycloak_subject='subject-1'`).Scan(&badNonceSessions); err != nil {
		t.Fatal(err)
	}
	if badNonceSessions != 0 {
		t.Fatalf("bad nonce created %d sessions", badNonceSessions)
	}

	good := runCallback(login.Nonce)
	if good.Code != http.StatusFound || good.Header().Get("Location") != "/chat/welcome" {
		t.Fatalf("callback response: %d %q", good.Code, good.Header().Get("Location"))
	}
	cookies := good.Result().Cookies()
	var sessionCookie, clearedLogin *http.Cookie
	for _, c := range cookies {
		switch c.Name {
		case SessionCookieName:
			sessionCookie = c
		case loginCookieName:
			clearedLogin = c
		}
	}
	if sessionCookie == nil || !sessionCookie.Secure || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteStrictMode || sessionCookie.Path != "/" {
		t.Fatalf("session cookie attributes: %+v", sessionCookie)
	}
	if clearedLogin == nil || clearedLogin.MaxAge >= 0 {
		t.Fatalf("login cookie not cleared: %+v", clearedLogin)
	}
	hash, err := HashSessionID(sessionCookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Load(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	user, err := databaseConn.Queries.GetUser(context.Background(), mustUUID(t, session.UserID))
	if err != nil {
		t.Fatal(err)
	}
	if user.DisplayName != "Test User" || user.Username != "test-user" || user.Email != "test@example.test" || user.KeycloakSubject != "subject-1" {
		t.Fatalf("upserted user: %+v", user)
	}
}

func TestSessionStoreCRUDAndUserUpsert(t *testing.T) {
	databaseConn, store := testStore(t)
	ctx := context.Background()
	id, err := store.UpsertUser(ctx, "store-subject", "", "first", "first@example.test")
	if err != nil {
		t.Fatal(err)
	}
	first, err := databaseConn.Queries.GetUser(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if first.Username != "store-subject" {
		t.Fatalf("username without preferred_username = %q, want subject", first.Username)
	}
	id2, err := store.UpsertUser(ctx, "store-subject", "updated-user", "updated", "updated@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if id != id2 {
		t.Fatal("upsert changed user ID")
	}
	user, err := databaseConn.Queries.GetUser(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if user.DisplayName != "updated" || user.Username != "updated-user" || user.Email != "updated@example.test" {
		t.Fatalf("user was not updated: %+v", user)
	}
	_, hash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	tokens := TokenSet{AccessToken: "access-1", RefreshToken: "refresh-1", IDToken: "id", Expiry: time.Now().Add(time.Hour)}
	if err = store.Create(ctx, hash, id, tokens, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tokens.AccessToken != "access-1" {
		t.Fatalf("loaded tokens: %+v", got.Tokens)
	}
	if err = store.Touch(ctx, hash[:], time.Now().Add(2*time.Hour), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	tokens.AccessToken = "access-2"
	tokens.RefreshToken = "refresh-2"
	if err = store.UpdateTokens(ctx, hash[:], tokens); err != nil {
		t.Fatal(err)
	}
	got, err = store.Load(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tokens.AccessToken != "access-2" || got.Tokens.RefreshToken != "refresh-2" {
		t.Fatalf("updated tokens: %+v", got.Tokens)
	}
	_, expiredHash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Create(ctx, expiredHash, id, tokens, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = store.DeleteExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load(ctx, expiredHash); err == nil {
		t.Fatal("expired session survived cleanup")
	}
	if err = store.Delete(ctx, hash[:]); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Load(ctx, hash); err == nil {
		t.Fatal("deleted session still loads")
	}
}

func TestMiddlewareIdentityAnonymousAndRefreshFailure(t *testing.T) {
	_, store := testStore(t)
	fake, provider := newFakeOIDC(t)
	defer fake.server.Close()
	s := testState(provider, store)
	id, err := store.UpsertUser(context.Background(), "middleware-subject", "middleware-user", "Middleware User", "m@example.test")
	if err != nil {
		t.Fatal(err)
	}
	tokens := TokenSet{AccessToken: jwtUnverified(map[string]any{"realm_access": map[string]any{"roles": []string{"harness-admin"}}}), RefreshToken: "bad-refresh", Expiry: time.Now().Add(time.Hour)}
	cookieID, _, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	// The cookie identifier must hash to the database key.
	hash, err := HashSessionID(cookieID)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Create(context.Background(), hash, id, tokens, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	handler := s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := FromContext(r.Context())
		if !ok {
			w.WriteHeader(204)
			return
		}
		if user.Subject != "middleware-subject" || user.Username != "middleware-user" || !user.IsAdmin || len(user.Roles) != 1 {
			http.Error(w, "bad identity", 500)
			return
		}
		w.WriteHeader(200)
	}))
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/", nil))
	if anonymous.Code != 204 {
		t.Fatalf("anonymous status=%d", anonymous.Code)
	}
	authReq := httptest.NewRequest(http.MethodGet, "/", nil)
	authReq.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookieID})
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authReq)
	if authRec.Code != 200 {
		t.Fatalf("authenticated status=%d body=%s", authRec.Code, authRec.Body.String())
	}
	fake.failRefresh.Store(true)
	tokens.Expiry = time.Now().Add(10 * time.Second)
	if err = store.UpdateTokens(context.Background(), hash[:], tokens); err != nil {
		t.Fatal(err)
	}
	refreshRec := httptest.NewRecorder()
	handler.ServeHTTP(refreshRec, authReq)
	if refreshRec.Code != 204 {
		t.Fatalf("refresh failure should be anonymous, status=%d", refreshRec.Code)
	}
	if _, err = store.Load(context.Background(), hash); err == nil {
		t.Fatal("failed refresh did not delete session")
	}
}

func TestRefreshSingleflightConcurrentRequests(t *testing.T) {
	_, store := testStore(t)
	fake, provider := newFakeOIDC(t)
	defer fake.server.Close()
	fake.refreshDelay = 150 * time.Millisecond
	s := testState(provider, store)
	id, err := store.UpsertUser(context.Background(), "refresh-subject", "refresh-user", "Refresh User", "r@example.test")
	if err != nil {
		t.Fatal(err)
	}
	cookieID, _, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashSessionID(cookieID)
	if err != nil {
		t.Fatal(err)
	}
	old := TokenSet{AccessToken: "old-access", RefreshToken: "refresh-one", Expiry: time.Now().Add(15 * time.Second)}
	if err = store.Create(context.Background(), hash, id, old, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var seen sync.Map
	handler := s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, e := AccessToken(r.Context())
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		seen.Store(token, true)
		w.WriteHeader(200)
	}))
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookieID})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			errs <- rec.Code
		}()
	}
	wg.Wait()
	close(errs)
	for code := range errs {
		if code != 200 {
			t.Fatalf("request status=%d", code)
		}
	}
	if calls := fake.refreshCalls.Load(); calls != 1 {
		t.Fatalf("token endpoint called %d times, want 1", calls)
	}
	if _, ok := seen.Load(jwtUnverified(map[string]any{"realm_access": map[string]any{"roles": []string{"harness-admin"}}})); !ok {
		t.Fatal("requests did not see new access token")
	}
	saved, err := store.Load(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Tokens.RefreshToken != "rotated-refresh" {
		t.Fatalf("refresh token not rotated: %+v", saved.Tokens)
	}
}

func testStore(t *testing.T) (*database.Database, *Store) {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("HARNESS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := "harness_auth_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	isolatedDSN := u.String()
	if err := database.Migrate(ctx, isolatedDSN, "up"); err != nil {
		t.Fatal(err)
	}
	d, err := database.Open(ctx, isolatedDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Pool.Close() })
	keyring, err := NewKeyring("active", map[string]string{"active": base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	return d, NewStore(d.Queries, keyring)
}
func testState(p *oidc.Provider, store *Store) *serverState {
	s, err := newServer(Settings{Issuer: "unused", ClientID: "harness", ClientSecret: "secret", RedirectURL: "https://app.test/api/auth/callback", IdleTimeout: 7 * 24 * time.Hour, MaxAge: 30 * 24 * time.Hour, AdminRole: "harness-admin"}, p, store)
	if err != nil {
		panic(err)
	}
	return s
}
func mustUUID(t *testing.T, value string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(value); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTokenRoles(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"realm_access":    map[string]any{"roles": []string{"user", "admin"}},
		"resource_access": map[string]any{"client": map[string]any{"roles": []string{"agent", "admin"}}},
	})
	token := "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
	roles := tokenRoles(token, "client")
	if len(roles) != 3 || roles[0] != "user" || roles[1] != "admin" || roles[2] != "agent" {
		t.Fatalf("roles = %v", roles)
	}
}

func oauthConfigForTest(p *oidc.Provider, client, redirect string) oauth2.Config {
	endpoint := p.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	return oauth2.Config{ClientID: client, ClientSecret: "secret", Endpoint: endpoint, RedirectURL: redirect, Scopes: []string{"openid", "profile", "email"}}
}
