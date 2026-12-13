package auth

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// DefaultMinTokenRemaining lets a turn capped at 8 minutes finish on the token it started with.
const DefaultMinTokenRemaining = 10 * time.Minute

// expiryFloor is the validity below which a token is treated as unusable.
const expiryFloor = 60 * time.Second

type Settings struct {
	Issuer, ClientID, ClientSecret, RedirectURL string
	Scopes                                      []string
	SessionKey                                  string
	OldSessionKeys                              []string
	IdleTimeout, MaxAge                         time.Duration
	// MinTokenRemaining is the validity an access token must still have when it is handed out for a call that
	// may run for minutes; shorter-lived tokens are refreshed first (T31: model calls carry this token).
	MinTokenRemaining time.Duration
	AdminRole         string
	// GatewayClient is the Keycloak client whose roles the gateway policies read from resource_access
	// (default "agentgateway"); the Access tab evaluates them.
	GatewayClient string
}

func LoadSettings() (Settings, error) {
	var s Settings
	var err error
	for name, dst := range map[string]*string{
		"OIDC_ISSUER": &s.Issuer, "OIDC_CLIENT_ID": &s.ClientID,
		"OIDC_CLIENT_SECRET": &s.ClientSecret, "OIDC_REDIRECT_URL": &s.RedirectURL,
		"SESSION_KEY":    &s.SessionKey,
		"ADMIN_ROLE":     &s.AdminRole,
		"GATEWAY_CLIENT": &s.GatewayClient,
	} {
		if *dst, err = config.String(name); err != nil {
			return s, err
		}
	}
	if s.SessionKey == "" {
		return s, errors.New("HARNESS_SESSION_KEY is required")
	}
	if _, err = base64.StdEncoding.Strict().DecodeString(s.SessionKey); err != nil {
		return s, fmt.Errorf("HARNESS_SESSION_KEY must be base64 encoded")
	}
	old, err := config.String("SESSION_KEYS_OLD")
	if err != nil {
		return s, err
	}
	s.OldSessionKeys = strings.Fields(old)
	s.Scopes = strings.Fields("openid profile email")
	if v, e := config.String("OIDC_SCOPES"); e != nil {
		return s, e
	} else if v != "" {
		seen := map[string]bool{"openid": true, "profile": true, "email": true}
		for _, x := range strings.Fields(v) {
			if !seen[x] {
				s.Scopes = append(s.Scopes, x)
				seen[x] = true
			}
		}
	}
	s.IdleTimeout, err = durationSetting("SESSION_IDLE_TIMEOUT", 7*24*time.Hour)
	if err != nil {
		return s, err
	}
	s.MaxAge, err = durationSetting("SESSION_MAX_AGE", 30*24*time.Hour)
	if err != nil {
		return s, err
	}
	s.MinTokenRemaining, err = durationSetting("TOKEN_MIN_REMAINING", DefaultMinTokenRemaining)
	if err != nil {
		return s, err
	}
	if s.GatewayClient == "" {
		s.GatewayClient = "agentgateway"
	}
	if s.AdminRole == "" {
		s.AdminRole = "harness-admin"
	}
	if s.Issuer == "" || s.ClientID == "" || s.ClientSecret == "" || s.RedirectURL == "" {
		return s, errors.New("OIDC issuer, client ID, client secret, and redirect URL are required")
	}
	return s, nil
}

func durationSetting(name string, fallback time.Duration) (time.Duration, error) {
	v, err := config.String(name)
	if err != nil {
		return 0, err
	}
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("HARNESS_%s must be a positive duration", name)
	}
	return d, nil
}
