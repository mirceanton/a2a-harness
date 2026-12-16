package renders

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
)

// fakeIssuer signs RS256 tokens like Keycloak, so the handler's verification path is exercised for
// real (mirrors mcp/identity_test.go).
type fakeIssuer struct {
	server *httptest.Server
	key    *rsa.PrivateKey
}

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{key: key}
	mux := http.NewServeMux()
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	issuer := f.server.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
		e := big.NewInt(int64(key.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
			"kty": "RSA", "kid": "test-key", "use": "sig", "alg": "RS256",
			"n": n, "e": base64.RawURLEncoding.EncodeToString(e),
		}}})
	})
	return f
}

func (f *fakeIssuer) verifier(t *testing.T, audience string) *oidc.IDTokenVerifier {
	t.Helper()
	p, err := oidc.NewProvider(t.Context(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return p.Verifier(&oidc.Config{ClientID: audience})
}

func (f *fakeIssuer) token(t *testing.T, claims map[string]any) string {
	t.Helper()
	now := time.Now()
	base := map[string]any{"iss": f.server.URL, "exp": now.Add(time.Hour).Unix(), "iat": now.Unix()}
	for k, v := range claims {
		base[k] = v
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "test-key", "typ": "JWT"})
	payload, _ := json.Marshal(base)
	unsigned := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// agentClaims is a service-account token: gateway audience, realm roles, no harness session.
func agentClaims(subject string, roles ...string) map[string]any {
	return map[string]any{
		"sub": subject, "aud": "agentgateway", "azp": "kagent-test-agent",
		"realm_access": map[string]any{"roles": roles},
	}
}

// fakeStore records objects and their content types (mirrors attachments/service_test.go).
type storedObject struct {
	data        []byte
	contentType string
}

type fakeStore map[string]storedObject

func (f fakeStore) Put(_ context.Context, key, contentType string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err == nil {
		f[key] = storedObject{data: data, contentType: contentType}
	}
	return err
}

func (f fakeStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	obj, ok := f[key]
	if !ok {
		return nil, attachments.ErrObjectMissing
	}
	return io.NopCloser(bytes.NewReader(obj.data)), nil
}

func (f fakeStore) Head(_ context.Context, key string) error {
	if _, ok := f[key]; !ok {
		return attachments.ErrObjectMissing
	}
	return nil
}

func (f fakeStore) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	return "https://objects.example/" + key, nil
}

func (f fakeStore) Remove(_ context.Context, key string) error {
	delete(f, key)
	return nil
}

type brokenStore struct {
	fakeStore
	putErr     error
	presignErr error
}

func (b brokenStore) Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	if b.putErr != nil {
		return b.putErr
	}
	return b.fakeStore.Put(ctx, key, contentType, body, size)
}

func (b brokenStore) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if b.presignErr != nil {
		return "", b.presignErr
	}
	return b.fakeStore.PresignGet(ctx, key, ttl)
}

// Minimal byte prefixes http.DetectContentType recognises as each image type.
var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n" + "0000000IHDR")
	jpegBytes = []byte("\xff\xd8\xff\xe0" + "0000JFIF")
	gifBytes  = []byte("GIF89a" + "000000")
	webpBytes = []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")
)

func testHandler(t *testing.T, issuer *fakeIssuer, store attachments.Store) *handler {
	t.Helper()
	return &handler{
		verifier: issuer.verifier(t, "agentgateway"), store: store,
		presignTTL: 15 * time.Minute, maxBytes: MaxRenderBytes,
		logger: slog.New(slog.DiscardHandler), limits: newIdentityLimiter(rateEvery, rateBurst),
	}
}

func renderRequest(t *testing.T, token string, build func(w *multipart.Writer)) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	build(writer)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/renders", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

// writeImage adds the file part; declared "" uses CreateFormFile's application/octet-stream.
func writeImage(t *testing.T, w *multipart.Writer, declared string, data []byte) {
	t.Helper()
	var part io.Writer
	var err error
	if declared == "" {
		part, err = w.CreateFormFile("file", "render.png")
	} else {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="file"; filename="render.png"`)
		header.Set("Content-Type", declared)
		part, err = w.CreatePart(header)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
}

func imageUpload(t *testing.T, token string, data []byte) *http.Request {
	t.Helper()
	return renderRequest(t, token, func(w *multipart.Writer) { writeImage(t, w, "", data) })
}

func TestRenderUpload(t *testing.T) {
	issuer := newFakeIssuer(t)
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole, "default-roles-homelab"))
	for _, tc := range []struct {
		name        string
		data        []byte
		contentType string
	}{
		{"png", pngBytes, "image/png"},
		{"jpeg", jpegBytes, "image/jpeg"},
		{"gif", gifBytes, "image/gif"},
		{"webp", webpBytes, "image/webp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := make(fakeStore)
			h := testHandler(t, issuer, store)
			req := renderRequest(t, token, func(w *multipart.Writer) {
				writeImage(t, w, tc.contentType, tc.data)
				if err := w.WriteField("caption", "a render"); err != nil {
					t.Fatal(err)
				}
			})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusCreated {
				t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
			}
			var resp uploadResponse
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.ContentType != tc.contentType || resp.Bytes != int64(len(tc.data)) {
				t.Fatalf("response = %+v", resp)
			}
			expires, err := time.Parse(time.RFC3339, resp.ExpiresAt)
			if err != nil || time.Until(expires) < 14*time.Minute || time.Until(expires) > 15*time.Minute {
				t.Fatalf("expires_at = %q (%v)", resp.ExpiresAt, err)
			}
			if len(store) != 1 {
				t.Fatalf("store = %v", store)
			}
			for key, obj := range store {
				if !strings.HasPrefix(key, "renders/") {
					t.Fatalf("key = %q, want renders/ prefix", key)
				}
				if resp.URL != "https://objects.example/"+key {
					t.Fatalf("url = %q, key %q", resp.URL, key)
				}
				if obj.contentType != tc.contentType || !bytes.Equal(obj.data, tc.data) {
					t.Fatalf("stored object = %+v", obj)
				}
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("cache control = %q", w.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestRenderUploadAuth(t *testing.T) {
	issuer := newFakeIssuer(t)
	expired := agentClaims("service-account-kagent-test", UploadRole)
	expired["exp"] = time.Now().Add(-time.Hour).Unix()
	wrongAudience := agentClaims("service-account-kagent-test", UploadRole)
	wrongAudience["aud"] = "harness"
	noSubject := agentClaims("", UploadRole)
	delete(noSubject, "sub")
	for _, tc := range []struct {
		name   string
		header string
	}{
		{"no bearer", ""},
		{"wrong scheme", "Basic abc"},
		{"empty bearer", "Bearer "},
		{"garbage token", "Bearer not-a-jwt"},
		{"expired token", "Bearer " + issuer.token(t, expired)},
		{"wrong audience", "Bearer " + issuer.token(t, wrongAudience)},
		{"missing subject", "Bearer " + issuer.token(t, noSubject)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := make(fakeStore)
			h := testHandler(t, issuer, store)
			req := imageUpload(t, "", pngBytes)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401 (body %s)", w.Code, w.Body.String())
			}
			if w.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Error("401 must carry the bearer challenge")
			}
			if len(store) != 0 {
				t.Fatal("rejected upload wrote to storage")
			}
		})
	}
}

func TestRenderUploadRoleEnforcement(t *testing.T) {
	issuer := newFakeIssuer(t)
	clientRoleOnly := agentClaims("service-account-kagent-test")
	clientRoleOnly["resource_access"] = map[string]any{"agentgateway": map[string]any{"roles": []string{UploadRole}}}
	for _, tc := range []struct {
		name   string
		claims map[string]any
		status int
	}{
		{"no roles", agentClaims("service-account-kagent-test"), http.StatusForbidden},
		{"other realm roles", agentClaims("service-account-kagent-test", "harness-user"), http.StatusForbidden},
		{"client role does not count", clientRoleOnly, http.StatusForbidden},
		{"realm role among others", agentClaims("service-account-kagent-test", "offline_access", UploadRole), http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := make(fakeStore)
			h := testHandler(t, issuer, store)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, imageUpload(t, issuer.token(t, tc.claims), pngBytes))
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.status, w.Body.String())
			}
			if tc.status != http.StatusCreated && len(store) != 0 {
				t.Fatal("rejected upload wrote to storage")
			}
		})
	}
}

func TestRenderUploadValidation(t *testing.T) {
	issuer := newFakeIssuer(t)
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))
	for _, tc := range []struct {
		name   string
		build  func(w *multipart.Writer)
		status int
	}{
		{"text is not an image", func(w *multipart.Writer) { writeImage(t, w, "image/png", []byte("just text, not an image at all")) }, http.StatusUnsupportedMediaType},
		{"svg is not accepted", func(w *multipart.Writer) {
			writeImage(t, w, "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
		}, http.StatusUnsupportedMediaType},
		{"html is not accepted", func(w *multipart.Writer) { writeImage(t, w, "image/png", []byte("<html><body>hi</body></html>")) }, http.StatusUnsupportedMediaType},
		{"empty file", func(w *multipart.Writer) { writeImage(t, w, "", nil) }, http.StatusUnsupportedMediaType},
		{"declared type disagrees with bytes", func(w *multipart.Writer) { writeImage(t, w, "image/png", gifBytes) }, http.StatusUnsupportedMediaType},
		{"no file field", func(w *multipart.Writer) {
			if err := w.WriteField("caption", "no file"); err != nil {
				t.Fatal(err)
			}
		}, http.StatusBadRequest},
		{"two file parts", func(w *multipart.Writer) {
			writeImage(t, w, "", pngBytes)
			writeImage(t, w, "", pngBytes)
		}, http.StatusBadRequest},
		{"extra file field", func(w *multipart.Writer) {
			writeImage(t, w, "", pngBytes)
			part, err := w.CreateFormFile("extra", "x.png")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(pngBytes); err != nil {
				t.Fatal(err)
			}
		}, http.StatusBadRequest},
		{"oversized caption", func(w *multipart.Writer) {
			writeImage(t, w, "", pngBytes)
			if err := w.WriteField("caption", strings.Repeat("x", maxCaptionBytes+1)); err != nil {
				t.Fatal(err)
			}
		}, http.StatusBadRequest},
		{"two captions", func(w *multipart.Writer) {
			writeImage(t, w, "", pngBytes)
			if err := w.WriteField("caption", "one"); err != nil {
				t.Fatal(err)
			}
			if err := w.WriteField("caption", "two"); err != nil {
				t.Fatal(err)
			}
		}, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := make(fakeStore)
			h := testHandler(t, issuer, store)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, renderRequest(t, token, tc.build))
			if w.Code != tc.status {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.status, w.Body.String())
			}
			if len(store) != 0 {
				t.Fatal("rejected upload wrote to storage")
			}
		})
	}
}

func TestRenderUploadSizeCap(t *testing.T) {
	issuer := newFakeIssuer(t)
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))
	// The default cap is 10 MiB: one byte over it is rejected before the bytes are read.
	store := make(fakeStore)
	h := testHandler(t, issuer, store)
	oversized := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), MaxRenderBytes)...)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, token, oversized))
	if w.Code != http.StatusRequestEntityTooLarge || len(store) != 0 {
		t.Fatalf("oversized upload: %d, store %d", w.Code, len(store))
	}
	// A body larger than the whole request bound is rejected while parsing.
	h = testHandler(t, issuer, store)
	h.maxBytes = 16
	w = httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, token, bytes.Repeat([]byte("x"), 128<<10)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: %d", w.Code)
	}
	// A file over the cap but inside the request bound is rejected on its declared size.
	h = testHandler(t, issuer, store)
	h.maxBytes = 16
	w = httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, token, append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 16)...)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized file: %d", w.Code)
	}
	if len(store) != 0 {
		t.Fatal("rejected uploads wrote to storage")
	}
}

func TestRenderUploadRateLimit(t *testing.T) {
	issuer := newFakeIssuer(t)
	store := make(fakeStore)
	h := testHandler(t, issuer, store)
	noisy := issuer.token(t, agentClaims("service-account-noisy", UploadRole))
	quiet := issuer.token(t, agentClaims("service-account-quiet", UploadRole))
	for i := 0; i < rateBurst; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, imageUpload(t, noisy, pngBytes))
		if w.Code != http.StatusCreated {
			t.Fatalf("upload %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, noisy, pngBytes))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("over burst: %d, want 429", w.Code)
	}
	// Another identity keeps its own budget.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, quiet, pngBytes))
	if w.Code != http.StatusCreated {
		t.Fatalf("other identity: %d, want 201", w.Code)
	}
}

func TestIdentityLimiterEvictsIdle(t *testing.T) {
	l := newIdentityLimiter(time.Minute, 1)
	now := time.Now()
	if !l.allow("a", now) || l.allow("a", now) {
		t.Fatal("burst 1 must allow once then deny")
	}
	// After the idle window the entry is evicted and the identity starts fresh.
	if !l.allow("a", now.Add(11*time.Minute)) {
		t.Fatal("idle identity must start with a fresh bucket")
	}
	if len(l.entries) != 1 {
		t.Fatalf("entries = %d, want 1 after eviction", len(l.entries))
	}
}

func TestRenderStoreUnavailable(t *testing.T) {
	issuer := newFakeIssuer(t)
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))
	h := testHandler(t, issuer, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, imageUpload(t, token, pngBytes))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}

func TestRenderStorageFailures(t *testing.T) {
	issuer := newFakeIssuer(t)
	token := issuer.token(t, agentClaims("service-account-kagent-test", UploadRole))
	t.Run("put fails", func(t *testing.T) {
		h := testHandler(t, issuer, brokenStore{fakeStore: make(fakeStore), putErr: errors.New("storage down")})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, imageUpload(t, token, pngBytes))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", w.Code)
		}
	})
	t.Run("presign fails and cleans up", func(t *testing.T) {
		store := make(fakeStore)
		h := testHandler(t, issuer, brokenStore{fakeStore: store, presignErr: errors.New("presign down")})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, imageUpload(t, token, pngBytes))
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", w.Code)
		}
		if len(store) != 0 {
			t.Fatal("failed presign must remove the orphaned object")
		}
	})
}
