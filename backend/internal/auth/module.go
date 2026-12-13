package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1connect "github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"
)

const loginCookieName = "__Host-harness_login"

type module struct {
	insecureCookies bool // test-only; production constructor always leaves this false.
	userTokens      *UserTokenProvider
	notifications   NotificationTester
	settings        func() SettingsService
	access          func() AccessService
}

func NewModule(tokenProviders ...*UserTokenProvider) app.Module {
	m := module{}
	if len(tokenProviders) > 0 {
		m.userTokens = tokenProviders[0]
	}
	return m
}
func NewModuleWithNotifications(tokens *UserTokenProvider, notifications NotificationTester, opts ...ModuleOption) app.Module {
	m := module{userTokens: tokens, notifications: notifications}
	for _, o := range opts {
		o(&m)
	}
	return m
}

// ModuleOption configures optional ProfileService collaborators.
type ModuleOption func(*module)

// WithSettings serves GetSettings and UpdateSettings from the settings module (resolved per call).
func WithSettings(f func() SettingsService) ModuleOption { return func(m *module) { m.settings = f } }

// WithAccess serves ListAccess from the access module (resolved per call).
func WithAccess(f func() AccessService) ModuleOption { return func(m *module) { m.access = f } }
func (module) Name() string                          { return "auth" }
func (m module) Register(ctx context.Context, d app.Deps, r *app.Registry) error {
	if d.Mode == "worker" {
		keyring, err := configuredKeyring()
		if err != nil {
			return err
		}
		r.Worker(CleanupRunner(NewStore(d.DB.Queries, keyring), 15*time.Minute))
		if m.userTokens != nil {
			// OIDC is optional for cleanup-only workers. When configured, install the
			// refresh-capable provider used by A2A resume work.
			if issuer, _ := config.String("OIDC_ISSUER"); issuer != "" {
				settings, settingsErr := LoadSettings()
				if settingsErr != nil {
					return settingsErr
				}
				provider, providerErr := oidc.NewProvider(ctx, settings.Issuer)
				if providerErr != nil {
					return fmt.Errorf("discover OIDC provider: %w", providerErr)
				}
				state, stateErr := newServer(settings, provider, NewStore(d.DB.Queries, keyring))
				if stateErr != nil {
					return stateErr
				}
				m.userTokens.setState(state)
			}
		}
		return nil
	}
	if d.Mode != "api" {
		return nil
	}
	settings, err := LoadSettings()
	if err != nil {
		return err
	}
	provider, err := oidc.NewProvider(ctx, settings.Issuer)
	if err != nil {
		return fmt.Errorf("discover OIDC provider: %w", err)
	}
	keys := map[string]string{"active": settings.SessionKey}
	for _, v := range settings.OldSessionKeys {
		id, key, ok := strings.Cut(v, ":")
		if !ok {
			return errors.New("SESSION_KEYS_OLD entries must be id:base64")
		}
		keys[id] = key
	}
	keyring, err := NewKeyring("active", keys)
	if err != nil {
		return err
	}
	state, err := newServer(settings, provider, NewStore(d.DB.Queries, keyring))
	if err != nil {
		return err
	}
	state.insecureCookies = m.insecureCookies
	if m.userTokens != nil {
		m.userTokens.setState(state)
	}
	r.Middleware(state.middleware)
	csrf, err := CSRF(state.publicOrigin)
	if err != nil {
		return err
	}
	r.Middleware(csrf)
	r.Route("GET /api/auth/login", http.HandlerFunc(state.login), false)
	r.Route("GET /api/auth/callback", http.HandlerFunc(state.callback), false)
	r.Route("GET /api/auth/logout", http.HandlerFunc(state.logout), false)
	r.Route("POST /api/auth/logout", http.HandlerFunc(state.logout), false)
	otel, err := otelconnect.NewServerInterceptor()
	if err != nil {
		return err
	}
	usageReport, err := usage.Configured(ctx, d.Config)
	if err != nil {
		return fmt.Errorf("configure usage: %w", err)
	}
	path := "/" + harnessv1connect.ProfileServiceName + "/"
	profile := server.ServiceHandler([]connect.ServerInterceptor{otel, Interceptor()}, func(s *connect.Server) {
		harnessv1connect.RegisterProfileServiceHandler(s, profileHandler{
			realm: realmFromIssuer(settings.Issuer), notifications: m.notifications, settings: m.settings, access: m.access, usageReport: usageReport,
		})
	})
	if err = r.Service(path, profile); err != nil {
		return err
	}
	return nil
}

type serverState struct {
	settings           Settings
	provider           *oidc.Provider
	oauth              oauth2.Config
	verifier           *oidc.IDTokenVerifier
	store              *Store
	refresh            singleflight.Group
	publicOrigin       string
	endSessionEndpoint string
	insecureCookies    bool
}

func newServer(s Settings, p *oidc.Provider, store *Store) (*serverState, error) {
	u, err := url.Parse(s.RedirectURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("OIDC redirect URL must be absolute")
	}
	endpoint := p.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	var discovery struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	if err = p.Claims(&discovery); err != nil {
		return nil, fmt.Errorf("read OIDC discovery metadata: %w", err)
	}
	return &serverState{settings: s, provider: p, oauth: oauth2.Config{ClientID: s.ClientID, ClientSecret: s.ClientSecret, Endpoint: endpoint, RedirectURL: s.RedirectURL, Scopes: s.Scopes}, verifier: p.Verifier(&oidc.Config{ClientID: s.ClientID}), store: store, publicOrigin: u.Scheme + "://" + u.Host, endSessionEndpoint: discovery.EndSessionEndpoint}, nil
}

type loginState struct{ State, Nonce, Verifier, ReturnTo string }

func randomValue(n int) (string, error) {
	b := make([]byte, n)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func (s *serverState) login(w http.ResponseWriter, r *http.Request) {
	returnTo := r.URL.Query().Get("return_to")
	if !ValidReturnTo(returnTo) {
		returnTo = "/"
	}
	state, e := randomValue(32)
	if e != nil {
		http.Error(w, "login unavailable", 500)
		return
	}
	nonce, e := randomValue(32)
	if e != nil {
		http.Error(w, "login unavailable", 500)
		return
	}
	verifier := oauth2.GenerateVerifier()
	value := loginState{State: state, Nonce: nonce, Verifier: verifier, ReturnTo: returnTo}
	raw, e := json.Marshal(value)
	if e != nil {
		http.Error(w, "login unavailable", 500)
		return
	}
	encrypted, e := s.store.keyring.Seal(raw)
	if e != nil {
		http.Error(w, "login unavailable", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: loginCookieName, Value: encrypted, Path: "/", Secure: !s.insecureCookies, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, s.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}
func (s *serverState) callback(w http.ResponseWriter, r *http.Request) {
	fail := func() {
		http.SetCookie(w, &http.Cookie{Name: loginCookieName, Path: "/", Secure: !s.insecureCookies, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
		http.Redirect(w, r, "/?auth_error=1", http.StatusFound)
	}
	cookie, e := r.Cookie(loginCookieName)
	if e != nil {
		fail()
		return
	}
	plain, e := s.store.keyring.Open(cookie.Value)
	if e != nil {
		fail()
		return
	}
	var login loginState
	if json.Unmarshal(plain, &login) != nil || r.URL.Query().Get("state") == "" || r.URL.Query().Get("state") != login.State {
		fail()
		return
	}
	if r.URL.Query().Get("error") != "" {
		fail()
		return
	}
	tok, e := s.oauth.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(login.Verifier))
	if e != nil {
		fail()
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		fail()
		return
	}
	idToken, e := s.verifier.Verify(r.Context(), rawID)
	if e != nil {
		fail()
		return
	}
	var claims struct {
		Nonce             string `json:"nonce"`
		Name              string `json:"name"`
		Email             string `json:"email"`
		PreferredUsername string `json:"preferred_username"`
	}
	if idToken.Claims(&claims) != nil || claims.Nonce != login.Nonce || idToken.Subject == "" {
		fail()
		return
	}
	name := claims.Name
	if name == "" {
		name = claims.PreferredUsername
	}
	userID, e := s.store.UpsertUser(r.Context(), idToken.Subject, claims.PreferredUsername, name, claims.Email)
	if e != nil {
		fail()
		return
	}
	if e = s.store.queries.SetUserAdmin(r.Context(), db.SetUserAdminParams{ID: userID, IsAdmin: slices.Contains(tokenRoles(tok.AccessToken, s.settings.ClientID), s.settings.AdminRole)}); e != nil {
		fail()
		return
	}
	sessionID, hash, e := NewSessionID()
	if e != nil {
		fail()
		return
	}
	tokens := tokenSet(tok, rawID)
	now := time.Now()
	initialExpiry := now.Add(s.settings.IdleTimeout)
	if absolute := now.Add(s.settings.MaxAge); absolute.Before(initialExpiry) {
		initialExpiry = absolute
	}
	if e = s.store.Create(r.Context(), hash, userID, tokens, initialExpiry); e != nil {
		fail()
		return
	}
	sessionCookie := SessionCookie(sessionID, s.settings.MaxAge)
	sessionCookie.Secure = !s.insecureCookies
	http.SetCookie(w, sessionCookie)
	http.SetCookie(w, &http.Cookie{Name: loginCookieName, Path: "/", Secure: !s.insecureCookies, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	dest := login.ReturnTo
	if !ValidReturnTo(dest) {
		dest = "/"
	}
	http.Redirect(w, r, dest, http.StatusFound)
}
func tokenSet(t *oauth2.Token, id string) TokenSet {
	expires := t.Expiry
	if expires.IsZero() {
		expires = time.Now().Add(time.Hour)
	}
	refresh := t.RefreshToken
	return TokenSet{AccessToken: t.AccessToken, RefreshToken: refresh, IDToken: id, Expiry: expires}
}

func (s *serverState) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, e := r.Cookie(SessionCookieName)
		if e != nil {
			next.ServeHTTP(w, r)
			return
		}
		hash, e := HashSessionID(cookie.Value)
		if e != nil {
			next.ServeHTTP(w, r)
			return
		}
		session, e := s.store.Load(r.Context(), hash)
		if e != nil {
			next.ServeHTTP(w, r)
			return
		}
		session, err := s.freshSession(r.Context(), hash, session)
		if err != nil {
			_ = s.store.Delete(r.Context(), hash[:])
			next.ServeHTTP(w, r)
			return
		}
		uid, err := parseUUID(session.UserID)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		userRow, err := s.store.queries.GetUser(r.Context(), uid)
		if err != nil {
			next.ServeHTTP(w, r)
			return
		}
		roles := tokenRoles(session.Tokens.AccessToken, s.settings.ClientID)
		user := User{ID: session.UserID, Subject: userRow.KeycloakSubject, Username: userRow.Username, Name: userRow.DisplayName, Email: userRow.Email, Roles: roles,
			ClientRoles: clientRoles(session.Tokens.AccessToken, s.settings.GatewayClient)}
		for _, role := range roles {
			if role == s.settings.AdminRole {
				user.IsAdmin = true
			}
		}
		ctx := context.WithValue(r.Context(), identityKey{}, identity{user: user, token: func(context.Context) (string, error) { return session.Tokens.AccessToken, nil }})
		now := time.Now()
		expires := now.Add(s.settings.IdleTimeout)
		if absolute := session.CreatedAt.Add(s.settings.MaxAge); absolute.Before(expires) {
			expires = absolute
		}
		_ = s.store.Touch(r.Context(), hash[:], expires, now.Add(-time.Minute))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// minRemaining is how long a token must still be valid to be used as is.
func (s *serverState) minRemaining() time.Duration {
	if s.settings.MinTokenRemaining > 0 {
		return s.settings.MinTokenRemaining
	}
	return DefaultMinTokenRemaining
}

// freshSession refreshes a session whose access token has less than the minimum validity left. A failed refresh
// is an error only once the token is close to expiry; until then the still-usable token is kept.
func (s *serverState) freshSession(ctx context.Context, hash [32]byte, session Session) (Session, error) {
	remaining := time.Until(session.Tokens.Expiry)
	if remaining >= s.minRemaining() {
		return session, nil
	}
	value, err, _ := s.refresh.Do(hex.EncodeToString(hash[:]), func() (any, error) { return s.refreshSession(ctx, hash, session) })
	if err != nil {
		if remaining >= expiryFloor {
			return session, nil
		}
		return Session{}, err
	}
	return value.(Session), nil
}

func (s *serverState) refreshSession(ctx context.Context, hash [32]byte, session Session) (Session, error) {
	if session.Tokens.RefreshToken == "" {
		return Session{}, errors.New("missing refresh token")
	}
	tok, err := s.oauth.TokenSource(ctx, &oauth2.Token{AccessToken: session.Tokens.AccessToken, RefreshToken: session.Tokens.RefreshToken, Expiry: time.Now().Add(-time.Second)}).Token()
	if err != nil {
		return Session{}, err
	}
	updated := tokenSet(tok, session.Tokens.IDToken)
	if updated.RefreshToken == "" {
		updated.RefreshToken = session.Tokens.RefreshToken
	}
	if err = s.store.UpdateTokens(ctx, hash[:], updated); err != nil {
		return Session{}, err
	}
	session.Tokens = updated
	return session, nil
}
func parseUUID(s string) (pgtype.UUID, error) {
	var out pgtype.UUID
	err := out.Scan(s)
	return out, err
}
func tokenRoles(token, client string) []string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return nil
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return nil
	}
	var c struct {
		Realm struct {
			Roles []string `json:"roles"`
		} `json:"realm_access"`
		Resource map[string]struct {
			Roles []string `json:"roles"`
		} `json:"resource_access"`
	}
	if json.Unmarshal(b, &c) != nil {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	for _, r := range append(c.Realm.Roles, c.Resource[client].Roles...) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// clientRoles reads the roles of one client from the token's resource_access, as the gateway does. They are kept
// apart from User.Roles (realm plus this app's own client) so access evaluation can tell the claim paths apart.
func clientRoles(token, client string) map[string][]string {
	out := map[string][]string{}
	if client == "" {
		return out
	}
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return out
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return out
	}
	var c struct {
		Resource map[string]struct {
			Roles []string `json:"roles"`
		} `json:"resource_access"`
	}
	if json.Unmarshal(b, &c) != nil {
		return out
	}
	if roles := c.Resource[client].Roles; len(roles) > 0 {
		out[client] = slices.Clone(roles)
	}
	return out
}
