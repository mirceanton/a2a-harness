package mcp

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"

	"github.com/mirceanton/a2a-harness/backend/internal/auth"
)

// fakeIssuer signs RS256 tokens like Keycloak, so the middleware's verification path is exercised for real.
type fakeIssuer struct {
	server *httptest.Server
	key    *rsa.PrivateKey
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key}
	mux := http.NewServeMux()
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	issuer := f.server.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
		e := big.NewInt(int64(key.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256",
			"n": n, "e": base64.RawURLEncoding.EncodeToString(e),
		}}})
	})
	return f
}

func (f *fakeIssuer) verifier(t *testing.T, audience string) *oidc.IDTokenVerifier {
	t.Helper()
	p, err := oidc.NewProvider(t.Context(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return p.Verifier(&oidc.Config{ClientID: audience})
}

func (f *fakeIssuer) token(t *testing.T, claims map[string]any) string {
	t.Helper()
	now := time.Now()
	base := map[string]any{"iss": f.server.URL, "exp": now.Add(time.Hour).Unix(), "iat": now.Unix()}
	for k, v := range claims {
		base[k] = v
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	payload, _ := json.Marshal(base)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// stubUsers maps one subject to a fixed harness user id.
type stubUsers struct {
	subject string
	id      uuid.UUID
	err     error
}

func (s stubUsers) UserID(_ context.Context, subject string) (uuid.UUID, error) {
	if s.err != nil {
		return uuid.Nil, s.err
	}
	if subject != s.subject {
		return uuid.Nil, errNoUser
	}
	return s.id, nil
}

func testSettings() auth.Settings {
	return auth.Settings{ClientID: "harness", GatewayClient: "agentgateway", AdminRole: "harness-admin"}
}

func userClaims(subject string) map[string]any {
	return map[string]any{
		"sub": subject, "aud": "agentgateway", "preferred_username": "alice", "name": "Alice", "email": "alice@example.test",
		"realm_access":    map[string]any{"roles": []string{"harness-user"}},
		"resource_access": map[string]any{"harness": map[string]any{"roles": []string{"extra-app-role"}}, "agentgateway": map[string]any{"roles": []string{"mcp.harness"}}},
	}
}

// The middleware turns a valid caller token into the same identity the session middleware produces, and the
// token func hands the bearer back for gateway calls.
func TestIdentityMiddlewareInjectsCaller(t *testing.T) {
	issuer := newFakeIssuer(t)
	id := uuid.New()
	m := &identityMiddleware{verifier: issuer.verifier(t, "agentgateway"), users: stubUsers{subject: "sub-alice", id: id}, settings: testSettings()}
	var got auth.User
	var token string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		u, ok := auth.FromContext(r.Context())
		if !ok {
			t.Error("no identity on the request context")
			return
		}
		got = u
		tok, err := auth.AccessToken(r.Context())
		if err != nil {
			t.Errorf("AccessToken: %v", err)
		}
		token = tok
	})
	raw := issuer.token(t, userClaims("sub-alice"))
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+raw)
	rec := httptest.NewRecorder()
	m.wrap(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if got.ID != id.String() || got.Subject != "sub-alice" || got.Username != "alice" {
		t.Errorf("user = %+v", got)
	}
	if got.IsAdmin {
		t.Error("realm harness-user must not be admin")
	}
	// Roles merge realm and the app client's roles; the gateway client's roles stay apart, as the session middleware does.
	if !contains(got.Roles, "harness-user") || !contains(got.Roles, "extra-app-role") {
		t.Errorf("Roles = %v", got.Roles)
	}
	if contains(got.Roles, "mcp.harness") {
		t.Errorf("gateway client roles leaked into Roles: %v", got.Roles)
	}
	if !contains(got.ClientRoles["agentgateway"], "mcp.harness") {
		t.Errorf("ClientRoles = %v", got.ClientRoles)
	}
	if token != raw {
		t.Error("AccessToken must return the caller's bearer")
	}
}

func TestIdentityMiddlewareAdminRole(t *testing.T) {
	issuer := newFakeIssuer(t)
	claims := userClaims("sub-alice")
	claims["realm_access"] = map[string]any{"roles": []string{"harness-admin"}}
	m := &identityMiddleware{verifier: issuer.verifier(t, "agentgateway"), users: stubUsers{subject: "sub-alice", id: uuid.New()}, settings: testSettings()}
	var admin bool
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		u, _ := auth.FromContext(r.Context())
		admin = u.IsAdmin
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+issuer.token(t, claims))
	m.wrap(next).ServeHTTP(httptest.NewRecorder(), req)
	if !admin {
		t.Error("harness-admin realm role must set IsAdmin")
	}
}

func TestIdentityMiddlewareRefusals(t *testing.T) {
	issuer := newFakeIssuer(t)
	id := uuid.New()
	settings := testSettings()
	cases := []struct {
		name   string
		header string
		users  Users
		status int
	}{
		{"no bearer", "", stubUsers{subject: "sub-alice", id: id}, http.StatusUnauthorized},
		{"wrong scheme", "Basic abc", stubUsers{subject: "sub-alice", id: id}, http.StatusUnauthorized},
		{"garbage token", "Bearer not-a-jwt", stubUsers{subject: "sub-alice", id: id}, http.StatusUnauthorized},
		{"unknown subject", "Bearer " + issuer.token(t, userClaims("sub-stranger")), stubUsers{subject: "sub-alice", id: id}, http.StatusUnauthorized},
		{"lookup fails", "Bearer " + issuer.token(t, userClaims("sub-alice")), stubUsers{err: errors.New("db down")}, http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &identityMiddleware{verifier: issuer.verifier(t, "agentgateway"), users: tc.users, settings: settings, logger: discardLogger()}
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			m.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("handler must not run") })).ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.status, rec.Body.String())
			}
			if tc.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("401 must carry the bearer challenge")
			}
		})
	}
}

// A token for another audience (the harness web client, not the gateway) must not pass: the gateway forwards
// tokens with the gateway client's audience.
func TestIdentityMiddlewareWrongAudience(t *testing.T) {
	issuer := newFakeIssuer(t)
	claims := userClaims("sub-alice")
	claims["aud"] = "harness"
	m := &identityMiddleware{verifier: issuer.verifier(t, "agentgateway"), users: stubUsers{subject: "sub-alice", id: uuid.New()}, settings: testSettings()}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+issuer.token(t, claims))
	rec := httptest.NewRecorder()
	m.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("handler must not run") })).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
