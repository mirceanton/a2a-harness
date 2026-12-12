package credentials

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

const callbackURL = "https://harness.test" + CallbackPath

func (f *fixture) handler(user *uuid.UUID) http.Handler {
	return f.svc.CallbackHandler(func(context.Context) (uuid.UUID, error) {
		if *user == uuid.Nil {
			return uuid.Nil, errors.New("anonymous")
		}
		return *user, nil
	})
}

func (f *fixture) callback(h http.Handler, cookie *http.Cookie, q url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, CallbackPath+"?"+q.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func location(t *testing.T, rec *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestOAuthFlowAgainstMockProvider(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	h := f.handler(&alice)

	authURL, cookie, err := f.svc.StartOAuth(alice, "github")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	q := u.Query()
	if u.Host != strings.TrimPrefix(f.p.srv.URL, "http://") || u.Path != "/authorize" {
		t.Errorf("authorization URL = %s", authURL)
	}
	for k, want := range map[string]string{"response_type": "code", "client_id": "cid", "redirect_uri": callbackURL, "scope": "repo read:org", "code_challenge_method": "S256"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	state, challenge := q.Get("state"), q.Get("code_challenge")
	if len(state) < 32 || challenge == "" {
		t.Fatalf("state %q challenge %q", state, challenge)
	}
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 {
		t.Errorf("cookie attributes: %+v", cookie)
	}
	if strings.Contains(cookie.Value, state) {
		t.Error("the state cookie is not encrypted")
	}

	f.p.mintCode("code-1", challenge, "alice-gh")
	rec := f.callback(h, cookie, url.Values{"code": {"code-1"}, "state": {state}})
	if loc := location(t, rec); loc.Path != AppsPath || loc.Query().Get("connected") != "github" || loc.Host != "harness.test" {
		t.Fatalf("redirect = %s", loc)
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != stateCookie || c[0].MaxAge >= 0 {
		t.Errorf("state cookie not cleared: %+v", c)
	}
	tok, st, err := f.svc.TokenFor(ctx, alice, "github")
	if err != nil || st != StateConnected || tok != "gho_access_1" {
		t.Fatalf("TokenFor = %q %v %v", tok, st, err)
	}
	apps, _ := f.svc.List(ctx, alice)
	gh := apps[0]
	if gh.App.ID != "github" || gh.Row.AccountName != "alice-gh" || strings.Join(decodeStrings(gh.Row.Scopes), ",") != "repo,read:org" {
		t.Errorf("metadata: %+v", gh.Row)
	}
	// The exchange carried the verifier the challenge was made from, and the same redirect URI.
	last := f.p.exchanges[len(f.p.exchanges)-1]
	if last.Get("code_verifier") == "" || last.Get("redirect_uri") != callbackURL {
		t.Errorf("token request = %v", last)
	}
	var n int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action='connected_app.oauth_connect'`).Scan(&n)
	if n != 1 {
		t.Errorf("oauth_connect audit entries = %d", n)
	}
	for _, secret := range []string{"gho_access_1", "ghr_refresh_1", "code-1", state} {
		if strings.Contains(f.log.String(), secret) {
			t.Errorf("log contains %q", secret)
		}
	}
}

func TestOAuthCallbackErrors(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice, bob := newUser(t, f.pool, "alice"), newUser(t, f.pool, "bob")
	current := alice
	h := f.handler(&current)
	start := func(user uuid.UUID) (string, string, *http.Cookie) {
		a, c, err := f.svc.StartOAuth(user, "github")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(a)
		return u.Query().Get("state"), u.Query().Get("code_challenge"), c
	}
	tampered := func(c *http.Cookie) *http.Cookie {
		cc := *c
		cc.Value = cc.Value[:len(cc.Value)-2] + "AA"
		return &cc
	}

	type tc struct {
		name   string
		run    func() *httptest.ResponseRecorder
		wantEr string
	}
	cases := []tc{
		{"no cookie", func() *httptest.ResponseRecorder {
			s, ch, _ := start(alice)
			f.p.mintCode("c-nocookie", ch, "x")
			return f.callback(h, nil, url.Values{"code": {"c-nocookie"}, "state": {s}})
		}, errInvalidState},
		{"state mismatch", func() *httptest.ResponseRecorder {
			_, ch, c := start(alice)
			f.p.mintCode("c-mismatch", ch, "x")
			return f.callback(h, c, url.Values{"code": {"c-mismatch"}, "state": {"forged"}})
		}, errInvalidState},
		{"tampered cookie", func() *httptest.ResponseRecorder {
			s, ch, c := start(alice)
			f.p.mintCode("c-tamper", ch, "x")
			return f.callback(h, tampered(c), url.Values{"code": {"c-tamper"}, "state": {s}})
		}, errInvalidState},
		{"cookie of another user", func() *httptest.ResponseRecorder {
			s, ch, c := start(bob)
			f.p.mintCode("c-other", ch, "x")
			return f.callback(h, c, url.Values{"code": {"c-other"}, "state": {s}}) // alice is signed in
		}, errInvalidState},
		{"expired state", func() *httptest.ResponseRecorder {
			s, ch, c := start(alice)
			f.p.mintCode("c-expired", ch, "x")
			f.advance(stateTTL + time.Minute)
			return f.callback(h, c, url.Values{"code": {"c-expired"}, "state": {s}})
		}, errInvalidState},
		{"no code", func() *httptest.ResponseRecorder {
			s, _, c := start(alice)
			return f.callback(h, c, url.Values{"state": {s}})
		}, errInvalidState},
		{"user denied", func() *httptest.ResponseRecorder {
			s, _, c := start(alice)
			return f.callback(h, c, url.Values{"error": {"access_denied"}, "error_description": {"nope"}, "state": {s}})
		}, errAccessDenied},
		{"provider error", func() *httptest.ResponseRecorder {
			s, _, c := start(alice)
			return f.callback(h, c, url.Values{"error": {"server_error"}, "state": {s}})
		}, errProviderDenied},
		{"unknown code", func() *httptest.ResponseRecorder {
			s, _, c := start(alice)
			return f.callback(h, c, url.Values{"code": {"never-issued"}, "state": {s}})
		}, errExchange},
		{"wrong PKCE verifier", func() *httptest.ResponseRecorder {
			s, _, c := start(alice)
			f.p.mintCode("c-pkce", "challenge-of-something-else", "x")
			return f.callback(h, c, url.Values{"code": {"c-pkce"}, "state": {s}})
		}, errExchange},
	}
	for _, c := range cases {
		rec := c.run()
		loc := location(t, rec)
		if loc.Path != AppsPath || loc.Query().Get("error") != c.wantEr || loc.Query().Get("connected") != "" {
			t.Errorf("%s: redirected to %s, want error=%s", c.name, loc, c.wantEr)
		}
		if got := rec.Result().Cookies(); len(got) != 1 || got[0].MaxAge >= 0 {
			t.Errorf("%s: state cookie not cleared", c.name)
		}
	}
	var stored int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM credentials`).Scan(&stored)
	if stored != 0 {
		t.Errorf("%d credentials stored by failed flows", stored)
	}

	// Anonymous callers get a 401, not a redirect.
	current = uuid.Nil
	if rec := f.callback(h, nil, url.Values{"code": {"x"}, "state": {"y"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous callback = %d", rec.Code)
	}
}

func TestStartOAuthRefusals(t *testing.T) {
	f := newFixture(t)
	u := uuid.New()
	if _, _, err := f.svc.StartOAuth(u, "grafana"); !errors.Is(err, ErrInvalid) {
		t.Errorf("token app: %v", err)
	}
	if _, _, err := f.svc.StartOAuth(u, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown app: %v", err)
	}
	f.svc.catalog.apps[0].clientSecret = ""
	if _, _, err := f.svc.StartOAuth(u, "github"); !errors.Is(err, ErrUnconfigured) {
		t.Errorf("no client secret: %v", err)
	}
}

func TestOAuthReconnectReplacesCredential(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	h := f.handler(&alice)
	for i, code := range []string{"first", "second"} {
		a, c, err := f.svc.StartOAuth(alice, "github")
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(a)
		f.p.mintCode(code, u.Query().Get("code_challenge"), "alice-gh")
		f.callback(h, c, url.Values{"code": {code}, "state": {u.Query().Get("state")}})
		if i == 0 {
			if err := f.svc.MarkExpired(ctx, alice, "github"); err != nil {
				t.Fatal(err)
			}
		}
	}
	tok, st, err := f.svc.TokenFor(ctx, alice, "github")
	if err != nil || st != StateConnected || tok != "gho_access_2" {
		t.Fatalf("after reconnect: %q %v %v", tok, st, err)
	}
}

// The provider's one-time code and the state are in the callback's query string; otelhttp records the query
// on the request span, so the handler must overwrite it.
func TestCallbackKeepsTheQueryOutOfTraces(t *testing.T) {
	f := newFixture(t)
	alice := newUser(t, f.pool, "alice")
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	h := otelhttp.NewHandler(f.handler(&alice), "http.request", otelhttp.WithTracerProvider(tp))
	f.callback(h, nil, url.Values{"code": {"ONE-TIME-CODE"}, "state": {"STATE-VALUE"}})
	ended := spans.Ended()
	if len(ended) != 1 {
		t.Fatalf("%d spans", len(ended))
	}
	for _, a := range ended[0].Attributes() {
		if v := a.Value.String(); strings.Contains(v, "ONE-TIME-CODE") || strings.Contains(v, "STATE-VALUE") {
			t.Errorf("span attribute %s = %s", a.Key, v)
		}
	}
}

// A GitHub App's user-to-server tokens: no scopes (the app's permissions apply), an 8 hour access token, a
// refresh token that rotates, and errors answered with HTTP 200.
func TestGitHubAppUserTokenFlow(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	alice := newUser(t, f.pool, "alice")
	h := f.handler(&alice)
	f.p.appStyle, f.p.expiresIn = true, 28800
	f.svc.catalog.apps[0].OAuth.Scopes = nil

	authURL, cookie, err := f.svc.StartOAuth(alice, "github")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(authURL)
	if u.Query().Has("scope") || u.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization URL = %s", authURL)
	}
	f.p.mintCode("app-code", u.Query().Get("code_challenge"), "alice-gh")
	if loc := location(t, f.callback(h, cookie, url.Values{"code": {"app-code"}, "state": {u.Query().Get("state")}})); loc.Query().Get("connected") != "github" {
		t.Fatalf("redirect = %s", loc)
	}
	apps, _ := f.svc.List(ctx, alice)
	if gh := apps[0]; gh.Row.AccountName != "alice-gh" || len(decodeStrings(gh.Row.Scopes)) != 0 {
		t.Errorf("metadata: %+v", gh.Row)
	}
	first, _, _ := f.svc.TokenFor(ctx, alice, "github")

	// Eight hours later the access token is due; the refresh rotates both tokens.
	f.advance(8 * time.Hour)
	second, st, err := f.svc.TokenFor(ctx, alice, "github")
	if err != nil || st != StateConnected || second == first {
		t.Fatalf("after 8h: %q %v %v", second, st, err)
	}
	f.advance(8 * time.Hour)
	if third, _, err := f.svc.TokenFor(ctx, alice, "github"); err != nil || third == second {
		t.Fatalf("the rotated refresh token was not stored: %q %v", third, err)
	}

	// A refusal that is not about the user's grant (wrong client secret: HTTP 200 with an error) fails the
	// lookup but does not expire the app.
	f.advance(8 * time.Hour)
	f.svc.catalog.apps[0].clientSecret = "rotated-away"
	if tok, _, err := f.svc.TokenFor(ctx, alice, "github"); err == nil || tok != "" {
		t.Fatalf("a client misconfiguration returned %q, %v", tok, err)
	}
	if apps, _ = f.svc.List(ctx, alice); apps[0].State != StateConnected {
		t.Error("a client misconfiguration expired the user's app")
	}
	// A revoked refresh token does expire it.
	f.svc.catalog.apps[0].clientSecret = "csecret"
	f.p.mu.Lock()
	f.p.refresh = map[string]string{}
	f.p.mu.Unlock()
	if _, st, err := f.svc.TokenFor(ctx, alice, "github"); err != nil || st != StateExpired {
		t.Errorf("revoked refresh token: %v %v", st, err)
	}
}
