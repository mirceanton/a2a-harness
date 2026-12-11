package attachments

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestS3B2CompatibleRequests(t *testing.T) {
	const bucket = "mirceanton-harness-attachments"
	received := make(chan http.Header, 1)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+bucket+"/chat/file" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodPut:
			received <- r.Header.Clone()
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "test" {
				t.Errorf("PUT object: %q, %v", body, err)
			}
		case http.MethodHead:
			w.Header().Set("Content-Length", "4")
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("ETag", `"fake"`)
			w.Header().Set("Last-Modified", "Tue, 01 Dec 2026 10:00:00 GMT")
		default:
			http.Error(w, "unexpected method", http.StatusBadRequest)
		}
	}))
	defer stub.Close()

	cfg := S3Config{Endpoint: stub.URL, Bucket: bucket, Region: "eu-central-003",
		AccessKey: "test-key", SecretKey: "test-secret", PathStyle: true}
	store, err := NewS3Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), "chat/file", "text/plain", strings.NewReader("test"), 4); err != nil {
		t.Fatal(err)
	}
	headers := <-received
	for name := range headers {
		name = strings.ToLower(name)
		if strings.Contains(name, "checksum") || name == "x-amz-trailer" {
			t.Errorf("B2-incompatible header: %s", name)
		}
	}
	if strings.Contains(headers.Get("Content-Encoding"), "aws-chunked") ||
		!strings.Contains(headers.Get("Authorization"), "/eu-central-003/s3/aws4_request") {
		t.Fatal("expected a non-streaming SigV4 upload scoped to eu-central-003")
	}
	if err := store.Head(t.Context(), "chat/missing"); err != ErrObjectMissing {
		t.Fatalf("404 classification: %v", err)
	}

	cfg.Endpoint = "https://s3.eu-central-003.backblazeb2.com"
	store, err = NewS3Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := store.PresignGet(t.Context(), "chat/file", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	params := u.Query()
	if u.Scheme != "https" || u.Host != "s3.eu-central-003.backblazeb2.com" ||
		u.Path != "/"+bucket+"/chat/file" || params.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" ||
		params.Get("X-Amz-Expires") != "900" || len(params.Get("X-Amz-Signature")) != 64 ||
		!strings.HasSuffix(params.Get("X-Amz-Credential"), "/eu-central-003/s3/aws4_request") {
		t.Fatal("expected a 15m path-style, region-scoped SigV4 presigned GET")
	}
}

func TestConfigReadsCredentialsFromFilesAndDeliveryLimits(t *testing.T) {
	t.Setenv("HARNESS_S3_BUCKET", "attachments-test")
	t.Setenv("HARNESS_S3_ENDPOINT", "https://s3.eu-central-003.backblazeb2.com")
	t.Setenv("HARNESS_S3_REGION", "eu-central-003")
	t.Setenv("HARNESS_S3_INLINE_LIMIT_BYTES", "10")
	t.Setenv("HARNESS_S3_UPLOAD_LIMIT_BYTES", "100")
	t.Setenv("HARNESS_S3_PRESIGN_TTL", "3m")
	t.Setenv("HARNESS_S3_PATH_STYLE", "true")
	t.Setenv("HARNESS_S3_ACCESS_KEY", "ignored")
	for key, value := range map[string]string{"S3_ACCESS_KEY": "mounted-key", "S3_SECRET_KEY": "test-secret"} {
		file := filepath.Join(t.TempDir(), "credential")
		if err := os.WriteFile(file, []byte(value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HARNESS_"+key+"_FILE", file)
	}
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InlineLimit != 10 || cfg.MaxSizeBytes != 100 || cfg.PresignTTL != 3*time.Minute {
		t.Fatal("config did not apply delivery and upload limits")
	}
	signed, err := cfg.Store.PresignGet(t.Context(), "key", cfg.PresignTTL)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil || !strings.HasPrefix(u.Query().Get("X-Amz-Credential"), "mounted-key/") {
		t.Fatal("expected mounted credentials to take precedence")
	}
}
