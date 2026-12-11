package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	harnessv1connect "github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestKeycloakBrowserLoginRefreshLogout(t *testing.T) {
	if os.Getenv("HARNESS_TEST_KEYCLOAK") != "1" {
		t.Skip("set HARNESS_TEST_KEYCLOAK=1 to run Keycloak integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	dbURL := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dbURL == "" {
		pg, err := postgres.Run(ctx, "postgres:18",
			postgres.WithDatabase("harness"),
			postgres.WithUsername("harness"),
			postgres.WithPassword("harness"),
			testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(1).WithStartupTimeout(90*time.Second)),
		)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pg.Terminate(context.Background()) })
		dbURL, err = pg.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := database.Migrate(ctx, dbURL, "up"); err != nil {
		t.Fatal(err)
	}
	databaseConn, err := database.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { databaseConn.Pool.Close() })

	realmFile, err := filepath.Abs("testdata/realm.json")
	if err != nil {
		t.Fatal(err)
	}
	kc, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "quay.io/keycloak/keycloak:26.3.3",
			ExposedPorts: []string{"8080/tcp"},
			Env:          map[string]string{"KC_BOOTSTRAP_ADMIN_USERNAME": "admin", "KC_BOOTSTRAP_ADMIN_PASSWORD": "admin"},
			Cmd:          []string{"start-dev", "--import-realm"},
			Files: []testcontainers.ContainerFile{{
				HostFilePath:      realmFile,
				ContainerFilePath: "/opt/keycloak/data/import/harness-test-realm.json",
				FileMode:          0o644,
			}},
			WaitingFor: wait.ForLog("Listening on: http://0.0.0.0:8080").WithStartupTimeout(4 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kc.Terminate(context.Background()) })
	host, err := kc.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := kc.MappedPort(ctx, "8080/tcp")
	if err != nil {
		t.Fatal(err)
	}
	issuer := fmt.Sprintf("http://%s:%s/realms/harness-test", host, port.Port())
	if err = waitForDiscovery(ctx, issuer+"/.well-known/openid-configuration"); err != nil {
		t.Fatal(err)
	}

	apiURL, cleanupAPI := integrationAPI(t, ctx, databaseConn, issuer)
	defer cleanupAPI()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: originTransport{base: http.DefaultTransport, origin: apiURL}}
	response, err := client.Get(apiURL + "/api/auth/login?return_to=%2Fwelcome")
	if err != nil {
		t.Fatal(err)
	}
	loginPage, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("Keycloak login page status=%d; body=%s", response.StatusCode, loginPage)
	}
	action, err := loginFormAction(string(loginPage))
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"username": {"alice"}, "password": {"alice-test-password"}}
	response, err = client.PostForm(action, form)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()

	profile := harnessv1connect.NewProfileServiceClient(client, apiURL+"/api")
	profileResponse, err := profile.GetProfile(ctx, connect.NewRequest(&harnessv1.GetProfileRequest{}))
	if err != nil {
		t.Fatalf("GetProfile after login: %v", err)
	}
	if profileResponse.Msg.DisplayName != "Alice Harness" ||
		profileResponse.Msg.Email != "alice@example.test" ||
		profileResponse.Msg.Initials != "AH" || !profileResponse.Msg.IsAdmin ||
		!contains(profileResponse.Msg.Roles, "harness-admin") {
		t.Fatalf("unexpected Alice profile: %+v", profileResponse.Msg)
	}

	sessionCookie := findCookie(jar.Cookies(mustURL(t, apiURL)), SessionCookieName)
	if sessionCookie == nil {
		t.Fatal("session cookie missing from jar")
	}
	hash, err := HashSessionID(sessionCookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(databaseConn.Queries, testKeyring(t))
	session, err := store.Load(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	refreshBefore := session.Tokens.RefreshToken
	session.Tokens.Expiry = time.Now().Add(-time.Minute)
	if err = store.UpdateTokens(ctx, hash[:], session.Tokens); err != nil {
		t.Fatal(err)
	}
	profileResponse, err = profile.GetProfile(ctx, connect.NewRequest(&harnessv1.GetProfileRequest{}))
	if err != nil {
		t.Fatalf("GetProfile after forced refresh: %v", err)
	}
	if profileResponse.Msg.Email != "alice@example.test" {
		t.Fatalf("profile after refresh: %+v", profileResponse.Msg)
	}
	session, err = store.Load(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	if session.Tokens.RefreshToken == "" || session.Tokens.RefreshToken == refreshBefore {
		t.Fatal("refresh token did not rotate")
	}

	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err = noRedirect.Get(apiURL + "/api/auth/logout")
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	logoutURL := response.Header.Get("Location")
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	logout, err := url.Parse(logoutURL)
	if err != nil {
		t.Fatal(err)
	}
	if logout.Path != "/realms/harness-test/protocol/openid-connect/logout" ||
		logout.Query().Get("id_token_hint") == "" ||
		logout.Query().Get("post_logout_redirect_uri") != apiURL+"/" {
		t.Fatalf("unexpected end-session redirect: %s", logout)
	}
	response, err = client.Get(logoutURL)
	if err != nil {
		t.Fatalf("follow end-session redirect: %v", err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	_ = response.Body.Close()
	profileResponse, err = profile.GetProfile(ctx, connect.NewRequest(&harnessv1.GetProfileRequest{}))
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetProfile after logout: response=%v err=%v code=%v", profileResponse, err, connect.CodeOf(err))
	}
}

type originTransport struct {
	base   http.RoundTripper
	origin string
}

func (t originTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	if strings.HasPrefix(copy.URL.String(), t.origin+"/api/") {
		copy.Header.Set("Origin", t.origin)
	}
	return t.base.RoundTrip(copy)
}

func waitForDiscovery(ctx context.Context, endpoint string) error {
	client := &http.Client{Timeout: 2 * time.Second}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err == nil {
			response, requestErr := client.Do(req)
			if requestErr == nil {
				_ = response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for OIDC discovery endpoint %s: %w", endpoint, ctx.Err())
		case <-ticker.C:
		}
	}
}

func integrationAPI(t *testing.T, ctx context.Context, d *database.Database, issuer string) (string, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	redirectURL := "http://" + listener.Addr().String() + "/api/auth/callback"
	values := map[string]string{
		"HARNESS_OIDC_ISSUER":          issuer,
		"HARNESS_OIDC_CLIENT_ID":       "harness",
		"HARNESS_OIDC_CLIENT_SECRET":   "harness-test-secret",
		"HARNESS_OIDC_REDIRECT_URL":    redirectURL,
		"HARNESS_OIDC_SCOPES":          "openid profile email",
		"HARNESS_SESSION_KEY":          base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"HARNESS_SESSION_IDLE_TIMEOUT": "168h",
		"HARNESS_SESSION_MAX_AGE":      "720h",
		"HARNESS_ADMIN_ROLE":           "harness-admin",
	}
	old := map[string]*string{}
	for key, value := range values {
		if prior, ok := os.LookupEnv(key); ok {
			copy := prior
			old[key] = &copy
		} else {
			old[key] = nil
		}
		if err := os.Setenv(key, value); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for key, value := range old {
			if value == nil {
				_ = os.Unsetenv(key)
			} else {
				_ = os.Setenv(key, *value)
			}
		}
	})
	deps := app.Deps{DB: d, Mode: "api", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	registry := app.NewRegistry(deps)
	if err := registry.Register(ctx, deps, []app.Module{module{insecureCookies: true}}); err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(registry.Handler("api"))
	server.Listener = listener
	server.Start()
	return server.URL, server.Close
}

var loginActionPattern = regexp.MustCompile(`(?is)<form[^>]+action="([^"]+)"`)

func loginFormAction(page string) (string, error) {
	match := loginActionPattern.FindStringSubmatch(page)
	if len(match) != 2 {
		return "", fmt.Errorf("Keycloak login form action not found")
	}
	return html.UnescapeString(match[1]), nil
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
func testKeyring(t *testing.T) *Keyring {
	t.Helper()
	keyring, err := NewKeyring("active", map[string]string{"active": base64.StdEncoding.EncodeToString(make([]byte, 32))})
	if err != nil {
		t.Fatal(err)
	}
	return keyring
}
