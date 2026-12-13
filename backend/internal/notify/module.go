package notify

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

type Module struct{ Service *Service }

func NewModule() *Module     { return &Module{Service: &Service{}} }
func (*Module) Name() string { return "notify" }
func (m *Module) Register(_ context.Context, d app.Deps, _ *app.Registry) error {
	get := func(key string) (string, error) { return config.String(key) }
	server, err := get("NTFY_URL")
	if err != nil {
		return err
	}
	token, err := get("NTFY_TOKEN")
	if err != nil {
		return err
	}
	topic, err := get("NTFY_TOPIC")
	if err != nil {
		return err
	}
	username, err := get("NTFY_USERNAME")
	if err != nil {
		return err
	}
	password, err := get("NTFY_PASSWORD")
	if err != nil {
		return err
	}
	pushoverToken, err := get("PUSHOVER_TOKEN")
	if err != nil {
		return err
	}
	pushoverKey, err := get("PUSHOVER_USER_KEY")
	if err != nil {
		return err
	}
	pushoverAll, err := get("PUSHOVER_DEFAULT_FOR_ALL")
	if err != nil {
		return err
	}
	forAll := false
	if pushoverAll != "" {
		if forAll, err = strconv.ParseBool(pushoverAll); err != nil {
			return errors.New("HARNESS_PUSHOVER_DEFAULT_FOR_ALL must be boolean")
		}
	}
	origin, err := get("PUBLIC_URL")
	if err != nil {
		return err
	}
	if origin == "" {
		redirect, e := get("OIDC_REDIRECT_URL")
		if e != nil {
			return e
		}
		if u, e := url.Parse(redirect); e == nil && u.Host != "" {
			origin = u.Scheme + "://" + u.Host
		}
	}
	s := m.Service
	s.queries = d.DB.Queries
	s.jobs = d.Jobs
	s.defaultTopic = topic
	s.publicURL = strings.TrimRight(origin, "/")
	s.channels = make(map[string]Channel)
	if server != "" {
		s.channels["ntfy"] = &Ntfy{Server: server, Token: token, Username: username, Password: password}
	}
	// Pushover is always available: each user supplies their own application token and user key.
	// HARNESS_PUSHOVER_TOKEN is only an optional operator fallback application token.
	s.channels["pushover"] = &Pushover{}
	s.pushoverToken = pushoverToken
	s.defaultPushoverKey = pushoverKey
	s.pushoverForAll = forAll
	email, err := smtpConfig(get)
	if err != nil {
		return err
	}
	if email != nil {
		s.channels["email"] = email
	}
	if s.push, err = pushConfig(get); err != nil {
		return err
	}
	worker.RegisterWorker(d.Jobs, &deliveryWorker{service: s})
	return nil
}
