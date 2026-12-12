package credentials

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	// CallbackPath is the OAuth redirect route; register this URL (public origin + path) with the provider.
	CallbackPath = "/api/connected-apps/oauth/callback"
	// AppsPath is where the callback sends the browser back to.
	AppsPath = "/profile/apps"

	stateCookie = "harness_oauth_state"
	stateTTL    = 10 * time.Minute
)

// oauthState is the sealed cookie of a flow in progress. It binds the flow to the browser that started it
// (the cookie) and to the signed-in user (the cookie's AAD), and carries the PKCE verifier, so nothing about
// a flow is stored on the server.
type oauthState struct {
	State    string    `json:"s"`
	Verifier string    `json:"v,omitempty"`
	App      string    `json:"a"`
	Expires  time.Time `json:"e"`
}

func stateAAD(user uuid.UUID) []byte { return []byte("harness-oauth-state/v1\x00" + user.String()) }

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Service) redirectURI() string { return s.public + CallbackPath }

// StartOAuth builds the provider's authorization URL and the state cookie the browser must carry back.
func (s *Service) StartOAuth(user uuid.UUID, appID string) (string, *http.Cookie, error) {
	app, ok := s.catalog.App(appID)
	if !ok {
		return "", nil, ErrNotFound
	}
	if app.Type != TypeOAuth {
		return "", nil, errors.Join(ErrInvalid, errors.New(app.Name+" connects with a token"))
	}
	if app.clientID == "" || app.clientSecret == "" || s.public == "" {
		return "", nil, errors.Join(ErrUnconfigured, errors.New(app.Name+" OAuth is not configured"))
	}
	st := oauthState{App: app.ID, Expires: s.now().Add(stateTTL)}
	var err error
	if st.State, err = randomString(32); err != nil {
		return "", nil, err
	}
	q := url.Values{"response_type": {"code"}, "client_id": {app.clientID}, "redirect_uri": {s.redirectURI()}, "state": {st.State}}
	if len(app.OAuth.Scopes) > 0 {
		q.Set("scope", strings.Join(app.OAuth.Scopes, " "))
	}
	if app.OAuth.PKCE {
		if st.Verifier, err = randomString(32); err != nil {
			return "", nil, err
		}
		sum := sha256.Sum256([]byte(st.Verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	plain, _ := json.Marshal(st)
	env, err := s.keys.Seal(plain, stateAAD(user))
	if err != nil {
		return "", nil, err
	}
	b64 := base64.RawURLEncoding.EncodeToString
	cookie := &http.Cookie{Name: stateCookie, Value: env.KeyID + "." + b64(env.WrappedDEK) + "." + b64(env.Ciphertext),
		Path: "/api/connected-apps/oauth/", MaxAge: int(stateTTL.Seconds()), HttpOnly: true,
		Secure: strings.HasPrefix(s.public, "https://"), SameSite: http.SameSiteLaxMode}
	u, _ := url.Parse(app.OAuth.AuthorizeURL)
	u.RawQuery = mergeQuery(u.RawQuery, q)
	return u.String(), cookie, nil
}

func mergeQuery(existing string, add url.Values) string {
	v, _ := url.ParseQuery(existing)
	for k, vals := range add {
		v[k] = vals
	}
	return v.Encode()
}

// Callback errors shown on the Connected apps page as ?error=<code>.
const (
	errInvalidState   = "invalid_state"
	errAccessDenied   = "access_denied"
	errProviderDenied = "provider_error"
	errExchange       = "exchange_failed"
	errUnavailable    = "unavailable"
)

// CallbackHandler completes the flow. The user must be signed in (wrap it in auth.Require); it always ends in
// a redirect to the Connected apps page, with ?connected=<app> or ?error=<code>.
func (s *Service) CallbackHandler(identity IdentityFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The provider's one-time code and state are in the query; keep them out of the trace.
		trace.SpanFromContext(r.Context()).SetAttributes(attribute.String("url.query", "[redacted]"), attribute.String("http.target", r.URL.Path))
		http.SetCookie(w, &http.Cookie{Name: stateCookie, Path: "/api/connected-apps/oauth/", MaxAge: -1, HttpOnly: true,
			Secure: strings.HasPrefix(s.public, "https://"), SameSite: http.SameSiteLaxMode})
		user, err := identity(r.Context())
		if err != nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		app, code := s.complete(r, user)
		target := s.public + AppsPath
		if code != "" {
			target += "?error=" + code
		} else {
			target += "?connected=" + url.QueryEscape(app)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// complete validates the callback and stores the credential. It returns the app or an error code; the
// details of a failure go to the log without the code, the token or the provider's text.
func (s *Service) complete(r *http.Request, user uuid.UUID) (string, string) {
	q := r.URL.Query()
	st, ok := s.readState(r, user)
	if !ok || subtle.ConstantTimeCompare([]byte(st.State), []byte(q.Get("state"))) != 1 {
		return "", errInvalidState
	}
	app, ok := s.catalog.App(st.App)
	if !ok || app.OAuth == nil {
		return "", errInvalidState
	}
	if e := q.Get("error"); e != "" {
		if e == "access_denied" {
			return "", errAccessDenied
		}
		return "", errProviderDenied
	}
	code := q.Get("code")
	if code == "" {
		return "", errInvalidState
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.redirectURI()}}
	if st.Verifier != "" {
		form.Set("code_verifier", st.Verifier)
	}
	g, err := s.tokenRequest(r.Context(), app, form)
	if err != nil {
		s.log.Warn("connected app: OAuth code exchange failed", "app", app.ID, "error", err)
		return "", errExchange
	}
	sec := secret{AccessToken: g.AccessToken, RefreshToken: g.RefreshToken, ExpiresAt: g.ExpiresAt}
	res, err := s.probe(r.Context(), app, g.AccessToken)
	if err != nil {
		s.log.Warn("connected app: new token not verified", "app", app.ID, "error", err)
	}
	scopes := g.Scopes
	if len(res.scopes) > 0 {
		scopes = res.scopes
	}
	if _, err := s.store(r.Context(), user, app, sec, res.account, scopes, "connected_app.oauth_connect", nil); err != nil {
		s.log.Error("connected app: storing the OAuth credential failed", "app", app.ID, "error", err)
		return "", errUnavailable
	}
	return app.ID, ""
}

func (s *Service) readState(r *http.Request, user uuid.UUID) (oauthState, bool) {
	c, err := r.Cookie(stateCookie)
	if err != nil {
		return oauthState{}, false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return oauthState{}, false
	}
	dec := base64.RawURLEncoding.Strict().DecodeString
	wrapped, err1 := dec(parts[1])
	ciphertext, err2 := dec(parts[2])
	if err1 != nil || err2 != nil {
		return oauthState{}, false
	}
	plain, err := s.keys.Open(Envelope{KeyID: parts[0], WrappedDEK: wrapped, Ciphertext: ciphertext}, stateAAD(user))
	if err != nil {
		return oauthState{}, false
	}
	var st oauthState
	if json.Unmarshal(plain, &st) != nil || st.State == "" || s.now().After(st.Expires) {
		return oauthState{}, false
	}
	return st, true
}
