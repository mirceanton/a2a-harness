package auth

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	harnessv1connect "github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/notify"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
)

// profileHandler is the single ProfileService implementation. T33/T34 should
// extend this type for their profile RPCs, not register a second service.
type profileHandler struct {
	harnessv1connect.UnimplementedProfileServiceHandler
	realm         string
	notifications NotificationTester
	usageReport   *usage.Service
	settings      func() SettingsService
	access        func() AccessService
}

func (h profileHandler) GetProfile(ctx context.Context, _ *connect.Request[harnessv1.GetProfileRequest]) (*connect.Response[harnessv1.GetProfileResponse], error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	return connect.NewResponse(&harnessv1.GetProfileResponse{
		DisplayName: user.Name,
		Username:    cmp.Or(user.Username, user.Subject), // Pre-migration users learn their username at next login.
		Email:       user.Email,
		Realm:       h.realm,
		Roles:       append([]string(nil), user.Roles...),
		Initials:    profileInitials(user.Name),
		IsAdmin:     user.IsAdmin,
	}), nil
}

// NotificationTester is supplied by the notifications module.
type NotificationTester interface {
	Test(context.Context, uuid.UUID, string) error
}

// SettingsService is supplied by the settings module (T34); the handler resolves it per call because the module
// registers after auth.
type SettingsService interface {
	Get(context.Context, uuid.UUID) (*harnessv1.Settings, error)
	Update(context.Context, uuid.UUID, *harnessv1.Settings) (*harnessv1.Settings, error)
}

// AccessService computes the Access tab (the access module); the handler resolves it per call because the
// cluster connection is built lazily.
type AccessService interface {
	ListAccess(context.Context, *harnessv1.ListAccessRequest) (*harnessv1.ListAccessResponse, error)
}

func (h profileHandler) ListAccess(ctx context.Context, req *connect.Request[harnessv1.ListAccessRequest]) (*connect.Response[harnessv1.ListAccessResponse], error) {
	if _, ok := FromContext(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	var svc AccessService
	if h.access != nil {
		svc = h.access()
	}
	if svc == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("access information is unavailable"))
	}
	resp, err := svc.ListAccess(ctx, req.Msg)
	if err != nil {
		return nil, internalUnlessConnect(err)
	}
	return connect.NewResponse(resp), nil
}

func (h profileHandler) settingsFor(ctx context.Context) (SettingsService, uuid.UUID, error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, uuid.Nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return nil, uuid.Nil, connect.NewError(connect.CodeInternal, errors.New("invalid user identity"))
	}
	if h.settings != nil {
		if svc := h.settings(); svc != nil {
			return svc, id, nil
		}
	}
	return nil, uuid.Nil, connect.NewError(connect.CodeUnavailable, errors.New("settings are unavailable"))
}

func (h profileHandler) GetSettings(ctx context.Context, _ *connect.Request[harnessv1.GetSettingsRequest]) (*connect.Response[harnessv1.GetSettingsResponse], error) {
	svc, id, err := h.settingsFor(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := svc.Get(ctx, id)
	if err != nil {
		return nil, internalUnlessConnect(err)
	}
	return connect.NewResponse(&harnessv1.GetSettingsResponse{Settings: settings}), nil
}

func (h profileHandler) UpdateSettings(ctx context.Context, req *connect.Request[harnessv1.UpdateSettingsRequest]) (*connect.Response[harnessv1.UpdateSettingsResponse], error) {
	svc, id, err := h.settingsFor(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := svc.Update(ctx, id, req.Msg.Settings)
	if err != nil {
		return nil, internalUnlessConnect(err)
	}
	return connect.NewResponse(&harnessv1.UpdateSettingsResponse{Settings: settings}), nil
}

// internalUnlessConnect keeps a service's coded error and hides anything else behind a generic internal error.
func internalUnlessConnect(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	return connect.NewError(connect.CodeInternal, errors.New("request failed"))
}

func (h profileHandler) TestNotification(ctx context.Context, req *connect.Request[harnessv1.TestNotificationRequest]) (*connect.Response[harnessv1.TestNotificationResponse], error) {
	user, ok := FromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("invalid user identity"))
	}
	if h.notifications == nil {
		return connect.NewResponse(&harnessv1.TestNotificationResponse{Message: "Notification service unavailable"}), nil
	}
	channel := notificationChannels[req.Msg.Channel]
	if err := h.notifications.Test(ctx, id, channel); err != nil {
		return connect.NewResponse(&harnessv1.TestNotificationResponse{Message: notify.UserMessage(err)}), nil
	}
	return connect.NewResponse(&harnessv1.TestNotificationResponse{Sent: true, Message: "Test notification sent"}), nil
}

func profileInitials(name string) string {
	var initials []rune
	for _, word := range strings.Fields(name) {
		for _, r := range word {
			initials = append(initials, unicode.ToUpper(r))
			break
		}
		if len(initials) == 2 {
			break
		}
	}
	return string(initials)
}

func realmFromIssuer(issuer string) string {
	u, err := url.Parse(issuer)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) >= 2 && parts[len(parts)-2] == "realms" {
		return parts[len(parts)-1]
	}
	return ""
}

func (s *serverState) logout(w http.ResponseWriter, r *http.Request) {
	dest := "/"
	cookie, err := r.Cookie(SessionCookieName)
	if err == nil {
		hash, hashErr := HashSessionID(cookie.Value)
		if hashErr == nil {
			session, loadErr := s.store.Load(r.Context(), hash)
			_ = s.store.Delete(r.Context(), hash[:])
			if loadErr == nil && session.Tokens.IDToken != "" && s.endSessionEndpoint != "" {
				if endpoint, parseErr := url.Parse(s.endSessionEndpoint); parseErr == nil {
					query := endpoint.Query()
					query.Set("id_token_hint", session.Tokens.IDToken)
					query.Set("post_logout_redirect_uri", s.publicOrigin+"/")
					endpoint.RawQuery = query.Encode()
					dest = endpoint.String()
				}
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: SessionCookieName, Path: "/", Secure: !s.insecureCookies, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	http.Redirect(w, r, dest, http.StatusFound)
}

// CleanupRunner returns a worker that periodically removes expired sessions.
func CleanupRunner(store *Store, interval time.Duration) func(context.Context) error {
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	return func(ctx context.Context) error {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				if err := store.DeleteExpired(ctx); err != nil {
					return err
				}
			}
		}
	}
}

// ConfiguredKeyring is the keyring built from HARNESS_SESSION_KEY(S_OLD), for modules that store reusable secrets.
func ConfiguredKeyring() (*Keyring, error) { return configuredKeyring() }

func configuredKeyring() (*Keyring, error) {
	key, err := config.String("SESSION_KEY")
	if err != nil {
		return nil, err
	}
	old, err := config.String("SESSION_KEYS_OLD")
	if err != nil {
		return nil, err
	}
	keys := map[string]string{"active": key}
	for _, entry := range strings.Fields(old) {
		id, value, ok := strings.Cut(entry, ":")
		if !ok {
			return nil, errors.New("SESSION_KEYS_OLD entries must be id:base64")
		}
		keys[id] = value
	}
	return NewKeyring("active", keys)
}
