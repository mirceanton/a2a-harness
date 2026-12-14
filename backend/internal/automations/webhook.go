package automations

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// The webhook contract (also in README.md and docs/deploy/checkpoint-4.md):
//
//	POST /api/automations/{id}/webhook   body: JSON, at most MaxBodyBytes
//
// Authentication, either one:
//
//	X-Harness-Signature: sha256=<lowercase hex HMAC-SHA256 of the raw body, keyed with the secret>
//	Authorization: Bearer <secret>           (for senders that cannot sign, such as Alertmanager)
//
// With the signature, X-Harness-Timestamp: <unix seconds> may be sent; the HMAC then covers "<timestamp>.<raw body>"
// and the request is refused when the timestamp is more than TimestampTolerance away from now, so a captured request
// cannot be replayed later. Without it, a captured request can be replayed.
const (
	SignatureHeader   = "X-Harness-Signature"
	TimestampHeader   = "X-Harness-Timestamp"
	IdempotencyHeader = "Idempotency-Key"
	// MaxBodyBytes bounds a payload (Alertmanager groups are far smaller).
	MaxBodyBytes = 256 << 10
	// TimestampTolerance is how far a signed timestamp may be from the server's clock.
	TimestampTolerance = 5 * time.Minute
)

// ServeWebhook handles POST /api/automations/{id}/webhook. It is public (no session): the secret is the credential.
// Every authentication failure is the same 401, so a caller learns neither whether the automation exists nor which
// part of the credential was wrong.
func (s *Service) ServeWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "payload too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unreadable body"})
		return
	}
	secret, a, ok := s.webhookSecret(r)
	if !ok {
		secret = []byte(strings.Repeat("x", 32)) // keep the cost of an unknown automation like a wrong secret
	}
	if !verify(secret, r, body, s.cfg.Now()) || !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	// Compare-and-swap prevents a concurrent secret rotation from being undone.
	if sealer, supports := s.cfg.Sealer.(interface{ NeedsReseal(string) bool }); supports && sealer.NeedsReseal(string(a.WebhookSecretEncrypted)) {
		if sealed, sealErr := s.cfg.Sealer.Seal(secret); sealErr != nil {
			s.cfg.Logger.Error("reseal webhook secret", "automation", fromPG(a.ID), "error", sealErr)
		} else if _, updateErr := s.q.ReencryptWebhookSecret(r.Context(), db.ReencryptWebhookSecretParams{ID: a.ID, WebhookSecretEncrypted: a.WebhookSecretEncrypted, WebhookSecretEncrypted_2: []byte(sealed)}); updateErr != nil {
			s.cfg.Logger.Error("reseal webhook secret", "automation", fromPG(a.ID), "error", updateErr)
		}
	}
	if a.Paused {
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "paused"}) // 2xx: the sender must not retry
		return
	}
	if len(body) > 0 && !json.Valid(body) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the payload must be JSON"})
		return
	}
	run, created, err := s.trigger(r.Context(), a, triggerKey(r, body), describe(body), body)
	switch {
	case err != nil:
		s.cfg.Logger.Error("webhook trigger", "automation", fromPG(a.ID), "error", err)
		http.Error(w, "try again", http.StatusInternalServerError) // senders retry on 5xx
	case !created:
		writeJSON(w, http.StatusOK, map[string]any{"status": "duplicate"})
	default:
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "started", "run": fromPG(run.ID).String()})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// webhookSecret loads the automation named in the path and decrypts its secret. ok is false for anything that is
// not an existing webhook automation with a secret.
func (s *Service) webhookSecret(r *http.Request) (secret []byte, a db.Automation, ok bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.cfg.Sealer == nil {
		return nil, a, false
	}
	a, err = s.q.GetAutomation(r.Context(), pg(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, a, false
	}
	if err != nil || a.TriggerKind != kindWebhook || len(a.WebhookSecretEncrypted) == 0 {
		return nil, a, false
	}
	secret, err = s.cfg.Sealer.Open(string(a.WebhookSecretEncrypted))
	return secret, a, err == nil
}

// verify checks the signature or the bearer token. Comparisons are constant-time.
func verify(secret []byte, r *http.Request, body []byte, now time.Time) bool {
	if sig := r.Header.Get(SignatureHeader); sig != "" {
		if signatureValid(secret, sig, r.Header.Get(TimestampHeader), body, now) {
			return true
		}
	}
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		a, b := sha256.Sum256([]byte(strings.TrimSpace(token))), sha256.Sum256(secret)
		return subtle.ConstantTimeCompare(a[:], b[:]) == 1
	}
	return false
}

func signatureValid(secret []byte, header, timestamp string, body []byte, now time.Time) bool {
	hexSig, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	if timestamp != "" {
		sec, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil {
			return false
		}
		if d := now.Sub(time.Unix(sec, 0)); d > TimestampTolerance || d < -TimestampTolerance {
			return false
		}
		mac.Write([]byte(timestamp + "."))
	}
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), got)
}

// Sign returns the signature header value for a body (and the timestamp header when timestamp is not empty); the
// documented contract in code, used by tests and available to tooling.
func Sign(secret string, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	if timestamp != "" {
		mac.Write([]byte(timestamp + "."))
	}
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// triggerKey makes redeliveries idempotent. Order: the sender's Idempotency-Key; then, for an Alertmanager-shaped
// payload (it has a groupKey), a hash of the whole body, which Alertmanager repeats byte for byte when it retries a
// failed delivery or re-notifies an unchanged group, while a changed alert set, a status change (firing to
// resolved) or a new alert episode (new startsAt) changes the body and so starts a new run; anything else gets a
// fresh key, meaning every delivery runs.
func triggerKey(r *http.Request, body []byte) string {
	if k := strings.TrimSpace(r.Header.Get(IdempotencyHeader)); k != "" && len(k) <= 200 {
		return "key:" + k
	}
	var p struct {
		GroupKey string `json:"groupKey"`
	}
	if json.Unmarshal(body, &p) == nil && p.GroupKey != "" {
		sum := sha256.Sum256(body)
		return "am:" + hex.EncodeToString(sum[:16])
	}
	return "hook:" + uuid.NewString()
}

// describe summarises a delivery for the run list: for Alertmanager "Webhook: firing HighCPU".
func describe(body []byte) string {
	var p struct {
		Status       string `json:"status"`
		CommonLabels struct {
			Alertname string `json:"alertname"`
		} `json:"commonLabels"`
	}
	if json.Unmarshal(body, &p) != nil || (p.Status == "" && p.CommonLabels.Alertname == "") {
		return "Webhook"
	}
	return strings.TrimSpace("Webhook: " + p.Status + " " + p.CommonLabels.Alertname)
}
