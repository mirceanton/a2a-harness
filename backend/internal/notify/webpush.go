package notify

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

var errPushDeviceGone = errors.New("push device expired")
var ErrPushUnavailable = errors.New("web push is unavailable")
var ErrInvalidPushDevice = errors.New("invalid or outdated push subscription")
var ErrPushDeviceInUse = errors.New("push subscription belongs to a different account")

var pushHTTPClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type WebPush struct {
	publicKey, privateKey, subject string
	client                         webpush.HTTPClient
}

type pushPayload struct {
	Title      string `json:"title"`
	Path       string `json:"path"`
	ApprovalID string `json:"approvalId,omitempty"`
}

func (w *WebPush) send(ctx context.Context, device db.PushDevice, payload pushPayload) error {
	if !pushEndpoint(device.Endpoint) {
		return &PermanentError{ErrInvalidPushDevice}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return &PermanentError{errors.New("invalid push payload")}
	}
	client := w.client
	if client == nil {
		client = pushHTTPClient
	}
	urgency := webpush.UrgencyNormal
	if payload.ApprovalID != "" || payload.Title == "Run failed" {
		urgency = webpush.UrgencyHigh
	}
	resp, err := webpush.SendNotificationWithContext(ctx, data, &webpush.Subscription{
		Endpoint: device.Endpoint,
		Keys:     webpush.Keys{Auth: device.Auth, P256dh: device.P256dh},
	}, &webpush.Options{
		VAPIDPublicKey: w.publicKey, VAPIDPrivateKey: w.privateKey, Subscriber: vapidSubscriber(w.subject),
		HTTPClient: client, TTL: 300, Urgency: urgency,
	})
	host := pushHost(device.Endpoint)
	if err != nil {
		// Network errors can contain the endpoint (a capability URL): keep only the host.
		return &DeliveryError{Msg: "push request failed", Stage: "request", Host: host}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	de := &DeliveryError{
		Msg: fmt.Sprintf("push service returned HTTP %d", resp.StatusCode), Stage: "push", Code: resp.StatusCode, Host: host,
		Reason: shortReason(raw, device.Endpoint, device.P256dh, device.Auth, w.privateKey),
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		de.Cause = errPushDeviceGone
		return de
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return de
	default:
		return &PermanentError{de}
	}
}

// Only known browser push services may receive requests. An authenticated user
// still controls the subscription endpoint, so generic HTTPS URLs aren't safe.
func pushEndpoint(endpoint string) bool {
	if len(endpoint) > 4096 {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" ||
		u.Host != u.Hostname() || u.Path == "" || u.Path == "/" {
		return false
	}
	host := u.Hostname()
	return host == "fcm.googleapis.com" || host == "updates.push.services.mozilla.com" ||
		strings.HasSuffix(host, ".push.apple.com") || strings.HasSuffix(host, ".notify.windows.com")
}

func validSubscriptionKeys(p256dh, auth string) bool {
	if len(p256dh) != 87 || len(auth) != 22 {
		return false
	}
	pk, keyErr := base64.RawURLEncoding.Strict().DecodeString(p256dh)
	secret, authErr := base64.RawURLEncoding.Strict().DecodeString(auth)
	_, pointErr := ecdh.P256().NewPublicKey(pk)
	return keyErr == nil && pointErr == nil && authErr == nil && len(secret) == 16
}

func (s *Service) VAPIDPublicKey() string {
	if s.push == nil {
		return ""
	}
	return s.push.publicKey
}

func (s *Service) PushDeviceRegistered(ctx context.Context, userID uuid.UUID, endpoint string) (bool, error) {
	if s.push == nil || !pushEndpoint(endpoint) {
		return false, nil
	}
	return s.queries.PushDeviceRegistered(ctx, db.PushDeviceRegisteredParams{
		UserID: pgID(userID), Endpoint: endpoint, VapidPublicKey: s.push.publicKey,
	})
}

func (s *Service) RegisterPushDevice(ctx context.Context, userID uuid.UUID, endpoint, p256dh, auth, publicKey string) error {
	log := s.log().With("channel", "web_push")
	if s.push == nil {
		log.WarnContext(ctx, "push device rejected", "reason", "web push not configured")
		return ErrPushUnavailable
	}
	switch {
	case publicKey != s.push.publicKey:
		log.WarnContext(ctx, "push device rejected", "reason", "vapid key mismatch (the browser subscribed with a different server key)")
		return ErrInvalidPushDevice
	case !pushEndpoint(endpoint):
		log.WarnContext(ctx, "push device rejected", "reason", "endpoint host not allowed", "host", pushHost(endpoint))
		return ErrInvalidPushDevice
	case !validSubscriptionKeys(p256dh, auth):
		log.WarnContext(ctx, "push device rejected", "reason", "invalid subscription keys", "host", pushHost(endpoint))
		return ErrInvalidPushDevice
	}
	n, err := s.queries.RegisterPushDevice(ctx, db.RegisterPushDeviceParams{
		UserID: pgID(userID), Endpoint: endpoint, P256dh: p256dh, Auth: auth, VapidPublicKey: publicKey,
	})
	if err == nil && n == 0 {
		log.WarnContext(ctx, "push device rejected", "reason", "subscription belongs to a different account", "host", pushHost(endpoint))
		return ErrPushDeviceInUse
	}
	if err == nil {
		log.InfoContext(ctx, "push device registered", "host", pushHost(endpoint))
	}
	return err
}

func (s *Service) RemovePushDevice(ctx context.Context, userID uuid.UUID, endpoint string) error {
	if !pushEndpoint(endpoint) {
		return ErrInvalidPushDevice
	}
	return s.queries.RemovePushDevice(ctx, db.RemovePushDeviceParams{UserID: pgID(userID), Endpoint: endpoint})
}

// vapidSubscriber returns the value for webpush.Options.Subscriber. The library prepends "mailto:" to anything
// that is not an https URL, so a configured "mailto:" prefix must be removed or the JWT subject would read
// "mailto:mailto:...", which push services reject. (pushConfig already does this; this keeps send safe for any
// WebPush built another way.)
func vapidSubscriber(subject string) string {
	if len(subject) >= 7 && strings.EqualFold(subject[:7], "mailto:") {
		return subject[7:]
	}
	return subject
}

// pushHost is the push service's host, safe to log (the rest of the endpoint is a capability URL).
func pushHost(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Hostname()
	}
	return ""
}
