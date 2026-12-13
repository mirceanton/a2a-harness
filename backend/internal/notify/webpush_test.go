package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

func TestWebPushDelivery(t *testing.T) {
	w := newTestVAPID(t)
	userKey, p256dh, auth := newTestSubscription(t)
	const endpoint = "https://fcm.googleapis.com/push/mock"
	approval, chat := uuid.New(), uuid.New()
	payload := pushPayload{Title: "Approval needed", Path: "/chat/" + chat.String(), ApprovalID: approval.String()}
	type delivery struct {
		body                    []byte
		authorization, encoding string
	}
	received := make(chan delivery, 1)
	mockPushServer(t, w, func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/push/mock" || r.Header.Get("TTL") != "300" {
			t.Error("unexpected push request")
		}
		body, _ := io.ReadAll(r.Body)
		received <- delivery{body, r.Header.Get("Authorization"), r.Header.Get("Content-Encoding")}
		rw.WriteHeader(http.StatusCreated)
	})
	if err := w.send(t.Context(), db.PushDevice{Endpoint: endpoint, P256dh: p256dh, Auth: auth}, payload); err != nil {
		t.Fatal(err)
	}
	delivered := <-received
	if delivered.encoding != "aes128gcm" {
		t.Fatal("expected RFC 8291 content encoding")
	}
	checkVAPID(t, delivered.authorization, w)
	var got pushPayload
	plaintext := decryptPush(t, delivered.body, userKey, auth)
	if err := json.Unmarshal(plaintext, &got); err != nil || got != payload {
		t.Fatal("decrypted push payload differs from the original")
	}
}

func TestPushDeviceLifecycle(t *testing.T) {
	pool, q := newNotifyDB(t)
	ctx := t.Context()
	owner, err := q.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "push-owner"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := q.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: "push-other"})
	if err != nil {
		t.Fatal(err)
	}
	ownerID, otherID := uuid.UUID(owner.ID.Bytes), uuid.UUID(other.ID.Bytes)
	_, p256dh, auth := newTestSubscription(t)
	w := newTestVAPID(t)
	attempts := make(chan string, 8)
	var failed atomic.Bool
	failed.Store(true)
	mockPushServer(t, w, func(rw http.ResponseWriter, r *http.Request) {
		attempts <- r.URL.Path
		switch {
		case r.URL.Path == "/gone":
			rw.WriteHeader(http.StatusGone)
		case r.URL.Path == "/not-found":
			rw.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/retry" && failed.Load():
			rw.WriteHeader(http.StatusTooManyRequests)
		default:
			rw.WriteHeader(http.StatusCreated)
		}
	})
	s := &Service{queries: q, push: w}
	const provider = "https://fcm.googleapis.com"
	for _, path := range []string{"/gone", "/ok", "/not-found", "/retry"} {
		for range 2 { // registering the same device is idempotent
			if err := s.RegisterPushDevice(ctx, ownerID, provider+path, p256dh, auth, w.publicKey); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, endpoint := range []string{"http://fcm.googleapis.com/m", "https://127.0.0.1/m", "https://fcm.googleapis.com.evil.test/m", "https://fcm.googleapis.com:444/m"} {
		if err := s.RegisterPushDevice(ctx, ownerID, endpoint, p256dh, auth, w.publicKey); !errors.Is(err, ErrInvalidPushDevice) {
			t.Fatalf("accepted unsafe endpoint: %v", err)
		}
	}
	if err := s.RegisterPushDevice(ctx, otherID, provider+"/ok", p256dh, auth, w.publicKey); !errors.Is(err, ErrPushDeviceInUse) {
		t.Fatalf("other owner could claim device: %v", err)
	}
	if err := s.RemovePushDevice(ctx, otherID, provider+"/ok"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.PushDeviceRegistered(ctx, ownerID, provider+"/ok"); err != nil || !ok {
		t.Fatalf("other owner could remove device: registered=%t, err=%v", ok, err)
	}
	if _, err := q.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{
		UserID: owner.ID, Channels: []byte(`{"web_push":{"enabled":true}}`), EventMatrix: []byte(`{}`), QuietHours: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	list := db.ListPushDevicesParams{UserID: owner.ID, VapidPublicKey: w.publicKey}
	before, err := q.ListPushDevices(ctx, list)
	if err != nil || len(before) != 4 {
		t.Fatalf("expected four devices: %d, %v", len(before), err)
	}
	var chat, task, approval uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO threads (owner_id, target_kind, agent_name, target)
		VALUES ($1, 'AGENT', 'test', '{}') RETURNING id`, owner.ID).Scan(&chat); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO tasks (owner_id, thread_id, a2a_task_id, a2a_context_id, state)
		VALUES ($1, $2, 'task', 'context', 'INPUT_REQUIRED') RETURNING id`, owner.ID, chat).Scan(&task); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO approvals (task_id, owner_id, requesting_agent, expires_at)
		VALUES ($1, $2, 'test', now() + interval '1 hour') RETURNING id`, task, owner.ID).Scan(&approval); err != nil {
		t.Fatal(err)
	}
	args := JobArgs{UserID: ownerID, Event: ApprovalNeededEvent, Message: Message{
		Title: "Private tool name", Body: "Private tool details", ChatID: &chat, ApprovalID: &approval,
	}}
	payload, err := s.pushPayload(ctx, args)
	if err != nil || payload != (pushPayload{Title: "Approval needed", Path: "/chat/" + chat.String(), ApprovalID: approval.String()}) {
		t.Fatalf("unexpected approval payload: %v", err)
	}
	if err := s.deliver(ctx, args, nil); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("retryable push did not propagate: %v", err)
	}
	remaining, err := q.ListPushDevices(ctx, list)
	if err != nil || len(remaining) != 2 || len(attempts) != 4 {
		t.Fatalf("expected two live devices after all four attempts: %v", err)
	}
	var delivered []string
	for _, device := range remaining {
		if strings.HasSuffix(device.Endpoint, "/ok") {
			delivered = append(delivered, "web_push:"+uuid.UUID(device.ID.Bytes).String())
		}
	}
	for range 4 {
		<-attempts
	}
	failed.Store(false)
	if err := s.deliver(ctx, args, delivered); err != nil || len(attempts) != 1 || <-attempts != "/retry" {
		t.Fatalf("expected retry only for the failed device: %v", err)
	}
	if err := s.RemovePushDevice(ctx, ownerID, provider+"/ok"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.PushDeviceRegistered(ctx, ownerID, provider+"/ok"); err != nil || ok {
		t.Fatalf("device not removed: registered=%t, err=%v", ok, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE approvals SET kind = 'ASK_USER' WHERE id = $1", approval); err != nil {
		t.Fatal(err)
	}
	if p, err := s.pushPayload(ctx, args); err != nil || p.ApprovalID != "" {
		t.Fatalf("question should open the chat without actions: %v", err)
	}
}

func newTestVAPID(t *testing.T) *WebPush {
	t.Helper()
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	config := map[string]string{
		"VAPID_PUBLIC_KEY": public, "VAPID_PRIVATE_KEY": private, "VAPID_SUBJECT": "mailto:push@example.test",
	}
	w, err := pushConfig(func(key string) (string, error) { return config[key], nil })
	if err != nil || w == nil {
		t.Fatalf("test VAPID configuration failed: %v", err)
	}
	return w
}

func newTestSubscription(t *testing.T) (*ecdh.PrivateKey, string, string) {
	t.Helper()
	userKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return userKey, base64.RawURLEncoding.EncodeToString(userKey.PublicKey().Bytes()), base64.RawURLEncoding.EncodeToString(auth)
}

type testPushClient func(*http.Request) (*http.Response, error)

func (c testPushClient) Do(r *http.Request) (*http.Response, error) { return c(r) }

func mockPushServer(t *testing.T, w *WebPush, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	w.client = testPushClient(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
		return server.Client().Do(r)
	})
}

func checkVAPID(t *testing.T, authorization string, w *WebPush) {
	t.Helper()
	signed, pub, ok := strings.Cut(strings.TrimPrefix(authorization, "vapid t="), ", k=")
	if !ok || pub != w.publicKey {
		t.Fatal("missing VAPID signature or public key")
	}
	raw, err := base64.RawURLEncoding.DecodeString(pub)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = jwt.Parse(signed, func(*jwt.Token) (any, error) { return key, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithAudience("https://fcm.googleapis.com"),
		jwt.WithSubject("mailto:push@example.test"), jwt.WithExpirationRequired())
	if err != nil {
		t.Fatalf("VAPID signature or claims invalid: %v", err)
	}
}

func decryptPush(t *testing.T, body []byte, userKey *ecdh.PrivateKey, auth string) []byte {
	t.Helper()
	if len(body) != 4096 || body[20] != 65 {
		t.Fatal("invalid encrypted push record size")
	}
	salt, sender := body[:16], body[21:86]
	senderKey, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := userKey.ECDH(senderKey)
	if err != nil {
		t.Fatal(err)
	}
	authBytes, err := base64.RawURLEncoding.DecodeString(auth)
	if err != nil {
		t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, n int) []byte {
		key, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	ikm := derive(shared, authBytes, "WebPush: info\x00"+string(userKey.PublicKey().Bytes())+string(sender), 32)
	block, err := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	data, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), body[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.TrimRight(data, "\x00")
	if len(data) == 0 || data[len(data)-1] != 2 {
		t.Fatal("invalid final record delimiter")
	}
	return data[:len(data)-1]
}

func TestVAPIDSubjectRequiredWithKeys(t *testing.T) {
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	config := map[string]string{"VAPID_PUBLIC_KEY": public, "VAPID_PRIVATE_KEY": private}
	if w, err := pushConfig(func(key string) (string, error) { return config[key], nil }); err == nil || w != nil {
		t.Fatalf("keys without a subject must be a configuration error, got %v, %v", w, err)
	}
}
