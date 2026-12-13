package notify

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
		VAPIDPublicKey: w.publicKey, VAPIDPrivateKey: w.privateKey, Subscriber: w.subject,
		HTTPClient: client, TTL: 300, Urgency: urgency,
	})
	if err != nil {
		return errors.New("push request failed") // network errors can contain the endpoint
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return errPushDeviceGone
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("push service returned HTTP %d", resp.StatusCode)
	default:
		return &PermanentError{fmt.Errorf("push service returned HTTP %d", resp.StatusCode)}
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
	if s.push == nil {
		return ErrPushUnavailable
	}
	if publicKey != s.push.publicKey || !pushEndpoint(endpoint) || !validSubscriptionKeys(p256dh, auth) {
		return ErrInvalidPushDevice
	}
	n, err := s.queries.RegisterPushDevice(ctx, db.RegisterPushDeviceParams{
		UserID: pgID(userID), Endpoint: endpoint, P256dh: p256dh, Auth: auth, VapidPublicKey: publicKey,
	})
	if err == nil && n == 0 {
		return ErrPushDeviceInUse
	}
	return err
}

func (s *Service) RemovePushDevice(ctx context.Context, userID uuid.UUID, endpoint string) error {
	if !pushEndpoint(endpoint) {
		return ErrInvalidPushDevice
	}
	return s.queries.RemovePushDevice(ctx, db.RemovePushDeviceParams{UserID: pgID(userID), Endpoint: endpoint})
}
