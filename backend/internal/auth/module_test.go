package auth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

func testOIDC(t *testing.T) (*oidc.Provider, func()) {
	t.Helper()
	var issuer string
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	issuer = server.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"keys":[]}`)) })
	p, err := oidc.NewProvider(t.Context(), issuer)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	return p, server.Close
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
	return oauth2.Config{ClientID: client, ClientSecret: "secret", Endpoint: p.Endpoint(), RedirectURL: redirect, Scopes: []string{"openid", "profile", "email"}}
}
