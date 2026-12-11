package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// ---- test DB schema setup (same pattern as a2a/harness_test.go) ----

type testDB struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

func newTestDB(t *testing.T) *testDB {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("harness_t13_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	// Build connection string with search_path.
	u := dsn
	if qIdx := strings.IndexByte(u, '?'); qIdx >= 0 {
		u = u[:qIdx] + "?search_path=" + schema + "&" + u[qIdx+1:]
	} else {
		u = u + "?search_path=" + schema
	}
	if err := database.Migrate(ctx, u, "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &testDB{pool: pool, q: db.New(pool)}
}

func (d *testDB) user(t *testing.T, name string) uuid.UUID {
	t.Helper()
	u, err := d.q.CreateUser(context.Background(), db.CreateUserParams{
		KeycloakSubject: name + "-" + uuid.NewString(),
		DisplayName:     name,
		Email:           name + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(u.ID)
}

func (d *testDB) thread(t *testing.T, owner uuid.UUID) uuid.UUID {
	t.Helper()
	th, err := d.q.CreateThread(context.Background(), db.CreateThreadParams{
		OwnerID:      pg(owner),
		TargetKind:   "MODEL",
		Target:       []byte(`{"ModelId":"test"}`),
		McpServerIds: []byte(`[]`),
		Title:        "test thread",
		Origin:       "CHAT",
	})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(th.ID)
}

// ---- tests ----

func TestUpload(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	owner := tdb.user(t, "alice")
	threadID := tdb.thread(t, owner)

	fake := NewFakeStore()
	svc := New(Config{Queries: tdb.q, Store: fake, Identity: testIdentity(owner)})

	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)

	// Upload a simple file.
	body := new(bytes.Buffer)
	body.WriteString("hello world")
	req := httptest.NewRequest(http.MethodPost, "/api/attachments", body)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
	// Build a proper multipart body.
	var mbuf bytes.Buffer
	mbuf.WriteString("--boundary\r\n")
	mbuf.WriteString("Content-Disposition: form-data; name=\"thread_id\"\r\n\r\n")
	mbuf.WriteString(threadID.String() + "\r\n")
	mbuf.WriteString("--boundary\r\n")
	mbuf.WriteString("Content-Disposition: form-data; name=\"file\"; filename=\"test.txt\"\r\n")
	mbuf.WriteString("Content-Type: text/plain\r\n\r\n")
	mbuf.WriteString("hello world\r\n")
	mbuf.WriteString("--boundary--\r\n")
	req.Body = io.NopCloser(&mbuf)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
	req.ContentLength = int64(mbuf.Len())

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp uploadResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Name != "test.txt" {
		t.Errorf("expected name test.txt, got %q", resp.Name)
	}
	if resp.ContentType != "text/plain" {
		t.Errorf("expected text/plain, got %q", resp.ContentType)
	}
	if resp.SizeBytes != 11 {
		t.Errorf("expected 11 bytes, got %d", resp.SizeBytes)
	}
	if resp.ID == "" {
		t.Error("expected non-empty id")
	}
	if resp.DownloadURL == "" {
		t.Error("expected non-empty download_url")
	}

	// Verify stored data indirectly by checking we can download it.
	// The fake store uses S3 keys, not attachment IDs.
	aid, _ := uuid.Parse(resp.ID)
	// Verify attachment record.
	att, err := tdb.q.GetAttachment(ctx, db.GetAttachmentParams{ID: pg(aid), OwnerID: pg(owner)})
	if err != nil {
		t.Fatal(err)
	}
	if att.Name != "test.txt" {
		t.Errorf("DB name: %q", att.Name)
	}
	if att.SizeBytes != 11 {
		t.Errorf("DB size: %d", att.SizeBytes)
	}

	// Download the file and verify content.
	req2 := httptest.NewRequest(http.MethodGet, "/api/attachments/"+aid.String(), nil)
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("download: expected 200, got %d: %s", w2.Code, w2.Body.String())
	}
	if w2.Body.String() != "hello world" {
		t.Errorf("download content: %q", w2.Body.String())
	}
}

func TestUploadOwnership(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	alice := tdb.user(t, "alice")
	bob := tdb.user(t, "bob")
	threadID := tdb.thread(t, alice)

	fake := NewFakeStore()
	// Use bob's identity to try uploading to alice's thread.
	svc := New(Config{Queries: tdb.q, Store: fake, Identity: testIdentity(bob)})

	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)

	var mbuf bytes.Buffer
	mbuf.WriteString("--boundary\r\n")
	mbuf.WriteString("Content-Disposition: form-data; name=\"thread_id\"\r\n\r\n")
	mbuf.WriteString(threadID.String() + "\r\n")
	mbuf.WriteString("--boundary\r\n")
	mbuf.WriteString("Content-Disposition: form-data; name=\"file\"; filename=\"hack.txt\"\r\n")
	mbuf.WriteString("Content-Type: text/plain\r\n\r\n")
	mbuf.WriteString("should not work\r\n")
	mbuf.WriteString("--boundary--\r\n")

	req := httptest.NewRequest(http.MethodPost, "/api/attachments", &mbuf)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=boundary")
	req.ContentLength = int64(mbuf.Len())

	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404 for foreign thread, got %d: %s", w.Code, w.Body.String())
	}
	_ = ctx
}

func TestDownload(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	owner := tdb.user(t, "alice")
	threadID := tdb.thread(t, owner)

	fake := NewFakeStore()
	svc := New(Config{Queries: tdb.q, Store: fake, Identity: testIdentity(owner)})

	// Create an attachment record directly.
	att, err := tdb.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID:     pg(owner),
		ThreadID:    pg(threadID),
		S3Key:       "test-key",
		Name:        "doc.pdf",
		ContentType: "application/pdf",
		SizeBytes:   100,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Put bytes in the fake store.
	if err := fake.Put(ctx, "test-key", "application/pdf", strings.NewReader("pdf content")); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+fromPG(att.ID).String(), nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if w.Body.String() != "pdf content" {
		t.Errorf("expected pdf content, got %q", w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/octet-stream" {
		// The fake store returns application/octet-stream as the S3 content type;
		// the handler falls back to the DB content_type when S3 type is empty.
		t.Errorf("content-type: %q", w.Header().Get("Content-Type"))
	}
}

func TestExpiredAttachment(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	owner := tdb.user(t, "alice")
	threadID := tdb.thread(t, owner)

	fake := NewFakeStore()
	svc := New(Config{Queries: tdb.q, Store: fake, Identity: testIdentity(owner)})

	// Create an attachment record.
	att, err := tdb.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID:     pg(owner),
		ThreadID:    pg(threadID),
		S3Key:       "expired-key",
		Name:        "gone.pdf",
		ContentType: "application/pdf",
		SizeBytes:   100,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Don't put anything in the fake store — this simulates S3 lifecycle removal.

	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)

	req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+fromPG(att.ID).String(), nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusGone {
		t.Errorf("expected 410 Gone, got %d: %s", w.Code, w.Body.String())
	}

	// The attachment should now be marked as expired in the DB.
	att2, err := tdb.q.GetAttachment(ctx, db.GetAttachmentParams{ID: att.ID, OwnerID: pg(owner)})
	if err != nil {
		t.Fatal(err)
	}
	if !att2.Expired {
		t.Error("expected attachment to be marked expired")
	}
}

func TestDeliveryInline(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	owner := tdb.user(t, "alice")
	threadID := tdb.thread(t, owner)

	fake := NewFakeStore()
	svc := New(Config{Queries: tdb.q, Store: fake, InlineLimit: 10 << 20})

	att, err := tdb.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID:     pg(owner),
		ThreadID:    pg(threadID),
		S3Key:       "small-key",
		Name:        "small.txt",
		ContentType: "text/plain",
		SizeBytes:   5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fake.Put(ctx, "small-key", "text/plain", strings.NewReader("hello")); err != nil {
		t.Fatal(err)
	}

	files, err := svc.Delivery(ctx, []uuid.UUID{fromPG(att.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	if string(files[0].Bytes) != "hello" {
		t.Errorf("inline bytes: %q", files[0].Bytes)
	}
	if files[0].URL != "" {
		t.Error("expected no URL for inline delivery")
	}
}

func TestDeliveryPresigned(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	owner := tdb.user(t, "alice")
	threadID := tdb.thread(t, owner)

	fake := NewFakeStore()
	svc := New(Config{Queries: tdb.q, Store: fake, InlineLimit: 2}) // tiny limit forces presigned

	att, err := tdb.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID:     pg(owner),
		ThreadID:    pg(threadID),
		S3Key:       "large-key",
		Name:        "large.bin",
		ContentType: "application/octet-stream",
		SizeBytes:   100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fake.Put(ctx, "large-key", "application/octet-stream", strings.NewReader("xxxx")); err != nil {
		t.Fatal(err)
	}

	files, err := svc.Delivery(ctx, []uuid.UUID{fromPG(att.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(files))
	}
	if files[0].URL == "" {
		t.Error("expected presigned URL for large file")
	}
	if files[0].Bytes != nil {
		t.Error("expected no inline bytes for presigned delivery")
	}
}

func TestValidateOwnership(t *testing.T) {
	tdb := newTestDB(t)
	ctx := context.Background()
	alice := tdb.user(t, "alice")
	bob := tdb.user(t, "bob")
	threadA := tdb.thread(t, alice)

	// Create attachment on alice's thread.
	att, err := tdb.q.CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID:     pg(alice),
		ThreadID:    pg(threadA),
		S3Key:       "alice-file",
		Name:        "a.txt",
		ContentType: "text/plain",
		SizeBytes:   10,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := New(Config{Queries: tdb.q, Store: NewFakeStore()})

	// Alice validates her own attachment on her own thread — should pass.
	atts, err := svc.ValidateOwnership(ctx, alice, threadA, []uuid.UUID{fromPG(att.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}

	// Bob tries to validate alice's attachment on a different thread — should fail.
	threadB := tdb.thread(t, bob)
	_, err = svc.ValidateOwnership(ctx, bob, threadB, []uuid.UUID{fromPG(att.ID)})
	if err == nil {
		t.Fatal("expected error for cross-owner validation")
	}
}

// ---- helper identity ----

func testIdentity(uid uuid.UUID) IdentityFunc {
	return func(context.Context) (uuid.UUID, error) { return uid, nil }
}

type fakeStore map[string][]byte

func NewFakeStore() fakeStore { return make(fakeStore) }

func (f fakeStore) Put(_ context.Context, key, _ string, body io.Reader) error {
	data, err := io.ReadAll(body)
	if err == nil {
		f[key] = data
	}
	return err
}

func (f fakeStore) Get(ctx context.Context, key string) (io.ReadCloser, string, error) {
	if err := f.Head(ctx, key); err != nil {
		return nil, "", err
	}
	return io.NopCloser(bytes.NewReader(f[key])), "application/octet-stream", nil
}

func (f fakeStore) Head(_ context.Context, key string) error {
	if _, ok := f[key]; !ok {
		return fmt.Errorf("key %q not found", key)
	}
	return nil
}

func (f fakeStore) PresignGet(ctx context.Context, key string, _ time.Duration) (string, error) {
	return "fake://" + key, f.Head(ctx, key)
}

func (f fakeStore) Remove(_ context.Context, key string) error {
	delete(f, key)
	return nil
}
