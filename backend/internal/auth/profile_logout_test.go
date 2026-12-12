package auth

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestInterceptorUnaryAndStreaming(t *testing.T) {
	interceptor := Interceptor()
	unaryCalled := false
	unary := interceptor.WrapUnary(func(ctx context.Context, _ connect.AnyRequest) (connect.AnyResponse, error) {
		unaryCalled = true
		return connect.NewResponse(&harnessv1.GetProfileResponse{}), nil
	})
	if _, err := unary(context.Background(), connect.NewRequest(&harnessv1.GetProfileRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous unary code=%v, err=%v", connect.CodeOf(err), err)
	}
	if unaryCalled {
		t.Fatal("anonymous unary handler ran")
	}
	ctx := context.WithValue(context.Background(), identityKey{}, identity{user: User{ID: "u"}})
	if _, err := unary(ctx, connect.NewRequest(&harnessv1.GetProfileRequest{})); err != nil || !unaryCalled {
		t.Fatalf("authenticated unary: called=%v err=%v", unaryCalled, err)
	}

	streamCalled := false
	stream := interceptor.WrapStreamingHandler(func(context.Context, connect.StreamingHandlerConn) error {
		streamCalled = true
		return nil
	})
	conn := testStreamingConn{}
	if err := stream(context.Background(), conn); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous streaming code=%v, err=%v", connect.CodeOf(err), err)
	}
	if streamCalled {
		t.Fatal("anonymous streaming handler ran")
	}
	if err := stream(ctx, conn); err != nil || !streamCalled {
		t.Fatalf("authenticated streaming: called=%v err=%v", streamCalled, err)
	}
}

type testStreamingConn struct{}

func (testStreamingConn) Spec() connect.Spec           { return connect.Spec{} }
func (testStreamingConn) Peer() connect.Peer           { return connect.Peer{} }
func (testStreamingConn) Receive(any) error            { return errors.New("unused") }
func (testStreamingConn) RequestHeader() http.Header   { return make(http.Header) }
func (testStreamingConn) Send(any) error               { return nil }
func (testStreamingConn) ResponseHeader() http.Header  { return make(http.Header) }
func (testStreamingConn) ResponseTrailer() http.Header { return make(http.Header) }

func TestRequire(t *testing.T) {
	called := false
	h := Require(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	anon := httptest.NewRecorder()
	h.ServeHTTP(anon, httptest.NewRequest(http.MethodGet, "/", nil))
	if anon.Code != http.StatusUnauthorized || called {
		t.Fatalf("anonymous require: code=%d called=%v", anon.Code, called)
	}
	ctx := context.WithValue(context.Background(), identityKey{}, identity{user: User{ID: "u"}})
	authenticated := httptest.NewRecorder()
	h.ServeHTTP(authenticated, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
	if authenticated.Code != 200 || !called {
		t.Fatalf("authenticated require: code=%d called=%v", authenticated.Code, called)
	}
}

func TestCSRFMiddleware(t *testing.T) {
	if err := ExemptCSRF("/api/test-machine/"); err != nil {
		t.Fatal(err)
	}
	if err := ExemptCSRFRoute("POST", "/api/test-route/{id}/hook"); err != nil {
		t.Fatal(err)
	}
	middleware, err := CSRF("https://app.example.test")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, path, method, fetchSite, origin string
		want                                  int
	}{
		{"same-origin", "/api/write", "POST", "same-origin", "", 204},
		{"none", "/api/write", "PUT", "none", "", 204},
		{"cross-site", "/api/write", "POST", "cross-site", "https://app.example.test", 403},
		{"same-site", "/api/write", "POST", "same-site", "", 403},
		{"missing-header-good-origin", "/api/write", "PATCH", "", "https://app.example.test", 204},
		{"missing-header-bad-origin", "/api/write", "POST", "", "https://evil.example", 403},
		{"missing-header-no-origin", "/api/write", "POST", "", "", 403},
		{"exempt-prefix", "/api/test-machine/event", "POST", "cross-site", "", 204},
		{"exempt-route", "/api/test-route/abc/hook", "POST", "", "", 204},
		{"exempt-route-other-method", "/api/test-route/abc/hook", "PUT", "", "", 403},
		{"exempt-route-sibling", "/api/test-route/abc/other", "POST", "", "", 403},
		{"exempt-route-deeper", "/api/test-route/abc/hook/x", "POST", "", "", 403},
		{"exempt-route-empty-segment", "/api/test-route//hook", "POST", "", "", 403},
		{"get-always-allowed", "/api/write", "GET", "cross-site", "", 204},
		{"outside-api", "/healthz", "POST", "cross-site", "", 204},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.fetchSite != "" {
				req.Header.Set("Sec-Fetch-Site", tc.fetchSite)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			rec := httptest.NewRecorder()
			middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d, want %d", rec.Code, tc.want)
			}
		})
	}
}

func TestLogoutDeletesSessionClearsCookieAndRedirects(t *testing.T) {
	_, store := testStore(t)
	fake, provider := newFakeOIDC(t)
	defer fake.server.Close()
	s := testState(provider, store)
	s.publicOrigin = "https://app.example.test"
	id, err := store.UpsertUser(context.Background(), "test-logout-subject", "logout-user", "Logout User", "logout@example.test")
	if err != nil {
		t.Fatal(err)
	}
	cookieID, hash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	tokens := TokenSet{AccessToken: "access", RefreshToken: "refresh", IDToken: "id-token-hint", Expiry: time.Now().Add(time.Hour)}
	if err = store.Create(context.Background(), hash, id, tokens, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: cookieID})
	rec := httptest.NewRecorder()
	s.logout(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("logout status=%d", rec.Code)
	}
	location, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Path != "/logout" || location.Query().Get("id_token_hint") != "id-token-hint" ||
		location.Query().Get("post_logout_redirect_uri") != "https://app.example.test/" {
		t.Fatalf("logout URL=%s", location)
	}
	cleared := rec.Result().Cookies()[0]
	if cleared.Name != SessionCookieName || cleared.MaxAge >= 0 || !cleared.Secure || !cleared.HttpOnly ||
		cleared.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie not cleared securely: %+v", cleared)
	}
	if _, err = store.Load(context.Background(), hash); err == nil {
		t.Fatal("logout left the session in the store")
	}

	anonymous := httptest.NewRecorder()
	s.logout(anonymous, httptest.NewRequest(http.MethodGet, "/api/auth/logout", nil))
	if anonymous.Header().Get("Location") != "/" {
		t.Fatalf("anonymous logout location=%q", anonymous.Header().Get("Location"))
	}
}

func TestGetProfileRequiresUserAndMapsProfile(t *testing.T) {
	handler := profileHandler{realm: "Home"}
	if _, err := handler.GetProfile(context.Background(), connect.NewRequest(&harnessv1.GetProfileRequest{})); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous GetProfile code=%v err=%v", connect.CodeOf(err), err)
	}
	user := User{ID: "u", Subject: "alice-subject", Username: "alice", Name: "Alice Example", Email: "alice@example.test", Roles: []string{"user", "harness-admin"}, IsAdmin: true}
	ctx := context.WithValue(context.Background(), identityKey{}, identity{user: user})
	response, err := handler.GetProfile(ctx, connect.NewRequest(&harnessv1.GetProfileRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	got := response.Msg
	if got.DisplayName != user.Name || got.Username != user.Username || got.Email != user.Email ||
		got.Realm != "Home" || got.Initials != "AE" || !got.IsAdmin ||
		len(got.Roles) != 2 || got.Roles[1] != "harness-admin" {
		t.Fatalf("profile response=%+v", got)
	}
	user.Username = ""
	legacyCtx := context.WithValue(context.Background(), identityKey{}, identity{user: user})
	response, err = handler.GetProfile(legacyCtx, connect.NewRequest(&harnessv1.GetProfileRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if response.Msg.Username != user.Subject {
		t.Fatalf("legacy username = %q, want subject %q", response.Msg.Username, user.Subject)
	}
}

func TestCleanupRunnerDeletesExpiredSessions(t *testing.T) {
	_, store := testStore(t)
	userID, err := store.UpsertUser(context.Background(), "test-cleanup-subject", "cleanup-user", "Cleanup User", "cleanup@example.test")
	if err != nil {
		t.Fatal(err)
	}
	_, expiredHash, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Create(context.Background(), expiredHash, userID, TokenSet{AccessToken: "expired"}, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- CleanupRunner(store, 10*time.Millisecond)(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, loadErr := store.Load(context.Background(), expiredHash)
		if loadErr != nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("cleanup tick did not delete expired session")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cleanup runner did not stop after cancellation")
	}
}

type notificationTestStub struct {
	err     error
	id      uuid.UUID
	channel string
}

func (s *notificationTestStub) Test(_ context.Context, id uuid.UUID, channel string) error {
	s.id = id
	s.channel = channel
	return s.err
}
func TestProfileTestNotification(t *testing.T) {
	id := uuid.New()
	stub := &notificationTestStub{}
	h := profileHandler{notifications: stub}
	req := connect.NewRequest(&harnessv1.TestNotificationRequest{Channel: harnessv1.NotificationChannel_NOTIFICATION_CHANNEL_NTFY})
	if _, err := h.TestNotification(context.Background(), req); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), identityKey{}, identity{user: User{ID: id.String()}})
	res, err := h.TestNotification(ctx, req)
	if err != nil || !res.Msg.Sent || stub.id != id || stub.channel != "ntfy" {
		t.Fatalf("%v %v %+v", res, err, stub)
	}
	stub.err = errors.New("secret")
	res, err = h.TestNotification(ctx, req)
	if err != nil || res.Msg.Sent || strings.Contains(res.Msg.Message, "secret") {
		t.Fatalf("%v %v", res, err)
	}
}
