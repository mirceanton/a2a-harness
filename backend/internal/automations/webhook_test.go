package automations

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

type hook struct {
	e      *env
	id     string
	secret string
	owner  Identity
}

func newHook(t *testing.T) (*hook, *env) {
	e := newEnv(t)
	owner := e.user("owner")
	a, secret := e.create(owner, webhookAuto("alerts"))
	if secret == "" || !strings.HasPrefix(secret, "whsec_") {
		t.Fatalf("secret = %q", secret)
	}
	if a.GetWebhook().GetUrl() != "https://harness.test/api/automations/"+a.Id+"/webhook" {
		t.Fatalf("url = %q", a.GetWebhook().GetUrl())
	}
	return &hook{e: e, id: a.Id, secret: secret, owner: owner}, e
}

// post sends a delivery through the same mux pattern the module registers.
func (h *hook) post(id, body string, headers map[string]string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/automations/{id}/webhook", h.e.svc.ServeWebhook)
	r := httptest.NewRequest(http.MethodPost, "/api/automations/"+id+"/webhook", strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func bearer(h *hook) map[string]string {
	return map[string]string{"Authorization": "Bearer " + h.secret}
}

func TestWebhookBearerStartsARun(t *testing.T) {
	h, e := newHook(t)
	w := h.post(h.id, alertmanagerBody, bearer(h))
	if w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), `"started"`) {
		t.Fatalf("response = %d %s", w.Code, w.Body)
	}
	runs := e.runs(h.id)
	if len(runs) != 1 || runs[0].State != runQueued || runs[0].TriggerDescription != "Webhook: firing HighCPU" {
		t.Fatalf("runs = %+v", runs)
	}
	e.execute(runs[0], alertmanagerBody)
	sent := e.runner.sent()
	if len(sent) != 1 || !strings.HasPrefix(sent[0].Text, "Alert HighCPU: [") {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestWebhookHMACSignature(t *testing.T) {
	h, e := newHook(t)
	body := `{"event":"deploy","n":1}`
	ok := h.post(h.id, body, map[string]string{SignatureHeader: Sign(h.secret, "", []byte(body))})
	if ok.Code != http.StatusAccepted {
		t.Fatalf("valid signature: %d %s", ok.Code, ok.Body)
	}
	// With a timestamp the HMAC covers "<timestamp>.<body>".
	ts := strconv.FormatInt(e.clock().Unix(), 10)
	ok = h.post(h.id, body, map[string]string{SignatureHeader: Sign(h.secret, ts, []byte(body)), TimestampHeader: ts})
	if ok.Code != http.StatusAccepted {
		t.Fatalf("valid signature with timestamp: %d %s", ok.Code, ok.Body)
	}
	if n := len(e.runs(h.id)); n != 2 {
		t.Fatalf("runs = %d", n)
	}
}

func TestWebhookRefusesBadCredentialsAlike(t *testing.T) {
	h, e := newHook(t)
	body := `{"event":"deploy"}`
	oldTS := strconv.FormatInt(e.clock().Add(-time.Hour).Unix(), 10)
	futureTS := strconv.FormatInt(e.clock().Add(time.Hour).Unix(), 10)
	nowTS := strconv.FormatInt(e.clock().Unix(), 10)
	cases := map[string]map[string]string{
		"no credentials":          {},
		"wrong bearer":            {"Authorization": "Bearer whsec_nope"},
		"wrong scheme":            {"Authorization": "Basic " + h.secret},
		"wrong signature":         {SignatureHeader: Sign("whsec_other", "", []byte(body))},
		"signature of other body": {SignatureHeader: Sign(h.secret, "", []byte(`{"event":"other"}`))},
		"no prefix":               {SignatureHeader: strings.TrimPrefix(Sign(h.secret, "", []byte(body)), "sha256=")},
		"not hex":                 {SignatureHeader: "sha256=zz"},
		"replayed timestamp":      {SignatureHeader: Sign(h.secret, oldTS, []byte(body)), TimestampHeader: oldTS},
		"future timestamp":        {SignatureHeader: Sign(h.secret, futureTS, []byte(body)), TimestampHeader: futureTS},
		"timestamp not signed":    {SignatureHeader: Sign(h.secret, "", []byte(body)), TimestampHeader: nowTS},
		"timestamp not a number":  {SignatureHeader: Sign(h.secret, "x", []byte(body)), TimestampHeader: "x"},
	}
	var first string
	for name, headers := range cases {
		w := h.post(h.id, body, headers)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, w.Code)
		}
		if first == "" {
			first = w.Body.String()
		} else if w.Body.String() != first {
			t.Errorf("%s: the body tells the failure apart: %q vs %q", name, w.Body, first)
		}
	}
	// An unknown automation, a malformed id and a schedule automation look the same as a wrong secret.
	cron, _ := e.create(h.owner, schedule24("daily", "0 9 * * *", "UTC"))
	for name, id := range map[string]string{"unknown": "9b2f6d0e-1b1a-4a53-8e9e-0d9a1c3a0b11", "malformed": "nope", "schedule": cron.Id} {
		if w := h.post(id, body, bearer(h)); w.Code != http.StatusUnauthorized || w.Body.String() != first {
			t.Errorf("%s: %d %q", name, w.Code, w.Body)
		}
	}
	if n := len(e.runs(h.id)); n != 0 {
		t.Fatalf("refused requests started %d runs", n)
	}
}

// Alertmanager retries a failed delivery with the same body, and re-notifies unchanged groups; both are one run.
// A new alert episode or a resolved notification changes the body and is a new run.
func TestWebhookDuplicatesStartOneRun(t *testing.T) {
	h, e := newHook(t)
	for i := range 3 {
		w := h.post(h.id, alertmanagerBody, bearer(h))
		want := http.StatusAccepted
		if i > 0 {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Fatalf("delivery %d: %d %s", i, w.Code, w.Body)
		}
	}
	if n, j := len(e.runs(h.id)), e.jobCount("automations.run"); n != 1 || j != 1 {
		t.Fatalf("runs = %d, jobs = %d", n, j)
	}
	resolved := strings.Replace(alertmanagerBody, `"status": "firing", "receiver"`, `"status": "resolved", "receiver"`, 1)
	if w := h.post(h.id, resolved, bearer(h)); w.Code != http.StatusAccepted {
		t.Fatalf("resolved: %d", w.Code)
	}
	// An explicit Idempotency-Key covers any sender; without a key or a groupKey every delivery runs.
	for range 2 {
		h.post(h.id, `{"x":1}`, map[string]string{"Authorization": "Bearer " + h.secret, IdempotencyHeader: "deploy-42"})
	}
	for range 2 {
		h.post(h.id, `{"x":1}`, bearer(h))
	}
	if n := len(e.runs(h.id)); n != 5 {
		t.Fatalf("runs = %d, want firing, resolved, one keyed, two unkeyed", n)
	}
}

func TestWebhookOtherResponses(t *testing.T) {
	h, e := newHook(t)
	big := `{"x":"` + strings.Repeat("a", MaxBodyBytes) + `"}`
	if w := h.post(h.id, big, bearer(h)); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("large body: %d", w.Code)
	}
	if w := h.post(h.id, `{nope`, bearer(h)); w.Code != http.StatusBadRequest {
		t.Errorf("not JSON: %d", w.Code)
	}
	if _, err := e.svc.Pause(context.Background(), h.owner, uuidOf(t, h.id), true); err != nil {
		t.Fatal(err)
	}
	if w := h.post(h.id, alertmanagerBody, bearer(h)); w.Code != http.StatusAccepted || !strings.Contains(w.Body.String(), "paused") {
		t.Errorf("paused: %d %s", w.Code, w.Body)
	}
	if n := len(e.runs(h.id)); n != 0 {
		t.Errorf("runs = %d", n)
	}
	// A paused automation still refuses bad credentials.
	if w := h.post(h.id, alertmanagerBody, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("paused, no credentials: %d", w.Code)
	}
}

func TestWebhookSecretIsEncryptedAndRotates(t *testing.T) {
	h, e := newHook(t)
	row, err := e.q.GetAutomation(context.Background(), pg(uuidOf(t, h.id)))
	if err != nil {
		t.Fatal(err)
	}
	if len(row.WebhookSecretEncrypted) == 0 || strings.Contains(string(row.WebhookSecretEncrypted), h.secret) || strings.Contains(string(row.WebhookSecretEncrypted), strings.TrimPrefix(h.secret, "whsec_")) {
		t.Fatalf("stored secret is not encrypted: %q", row.WebhookSecretEncrypted)
	}
	if plain, err := e.sealer.Open(string(row.WebhookSecretEncrypted)); err != nil || string(plain) != h.secret {
		t.Fatalf("stored secret does not decrypt: %v", err)
	}
	next, err := e.svc.RotateSecret(context.Background(), h.owner, uuidOf(t, h.id))
	if err != nil || next == h.secret {
		t.Fatalf("rotate: %q %v", next, err)
	}
	if w := h.post(h.id, `{"x":1}`, bearer(h)); w.Code != http.StatusUnauthorized {
		t.Errorf("the old secret still works: %d", w.Code)
	}
	if w := h.post(h.id, `{"x":1}`, map[string]string{"Authorization": "Bearer " + next}); w.Code != http.StatusAccepted {
		t.Errorf("the new secret does not work: %d", w.Code)
	}
	other := e.user("other")
	if _, err := e.svc.RotateSecret(context.Background(), other, uuidOf(t, h.id)); err != ErrNotFound {
		t.Errorf("another user rotated the secret: %v", err)
	}
	// The secret never appears in the automation resource.
	got, err := e.svc.Get(context.Background(), h.owner, uuidOf(t, h.id))
	if err != nil || strings.Contains(got.String(), next) {
		t.Errorf("get leaks the secret: %v", err)
	}
	_ = db.Run{}
}

func TestWebhookResealsOnlyAfterAuthentication(t *testing.T) {
	h, e := newHook(t)
	ctx := context.Background()
	id := pg(uuidOf(t, h.id))
	before, err := e.q.GetAutomation(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	old := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	newKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	legacy, _ := auth.NewKeyring("active", map[string]string{"active": old})
	envelope, _ := legacy.Seal([]byte(h.secret))
	if _, err := e.q.ReencryptWebhookSecret(ctx, db.ReencryptWebhookSecretParams{ID: id, WebhookSecretEncrypted: before.WebhookSecretEncrypted, WebhookSecretEncrypted_2: []byte(envelope)}); err != nil {
		t.Fatal(err)
	}
	rotated, _ := auth.NewKeyring("new", map[string]string{"new": newKey, "old": old})
	e.svc.cfg.Sealer = rotated
	if w := h.post(h.id, `{}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized: %d", w.Code)
	}
	row, _ := e.q.GetAutomation(ctx, id)
	if string(row.WebhookSecretEncrypted) != envelope {
		t.Fatal("unauthenticated request resealed secret")
	}
	if w := h.post(h.id, `{}`, bearer(h)); w.Code != http.StatusAccepted {
		t.Fatalf("authorized: %d", w.Code)
	}
	row, _ = e.q.GetAutomation(ctx, id)
	if rotated.NeedsReseal(string(row.WebhookSecretEncrypted)) {
		t.Fatal("secret was not resealed")
	}
	plain, err := rotated.Open(string(row.WebhookSecretEncrypted))
	if err != nil || string(plain) != h.secret {
		t.Fatalf("resealed secret: %v", err)
	}
	n, err := e.q.ReencryptWebhookSecret(ctx, db.ReencryptWebhookSecretParams{ID: id, WebhookSecretEncrypted: []byte(envelope), WebhookSecretEncrypted_2: []byte("stale")})
	if err != nil || n != 0 {
		t.Fatalf("stale update: %d %v", n, err)
	}
}
