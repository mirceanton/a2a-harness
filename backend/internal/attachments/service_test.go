package attachments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

func newTestDB(t *testing.T) *pgxpool.Pool {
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
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("harness_t13_%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if err = database.Migrate(ctx, u.String(), "up"); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func testThread(t *testing.T, q *db.Queries) (owner, thread uuid.UUID) {
	t.Helper()
	user, err := q.CreateUser(t.Context(), db.CreateUserParams{KeycloakSubject: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	th, err := q.CreateThread(t.Context(), db.CreateThreadParams{
		OwnerID: user.ID, TargetKind: "MODEL", Target: []byte(`{}`), McpServerIds: []byte(`[]`), Origin: "CHAT",
	})
	if err != nil {
		t.Fatal(err)
	}
	return fromPG(user.ID), fromPG(th.ID)
}

func upload(t *testing.T, mux http.Handler, thread uuid.UUID, content string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("thread_id", thread.String()); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, route, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestGeneratedDownload(t *testing.T) {
	ctx := t.Context()
	q := db.New(newTestDB(t))
	alice, thread := testThread(t, q)
	bob, other := testThread(t, q)
	owner := alice
	store := make(fakeStore)
	svc := New(Config{Queries: q, Store: store, MaxSizeBytes: 12, Identity: func(context.Context) (uuid.UUID, error) { return owner, nil }})
	if _, err := svc.SaveGenerated(ctx, alice, other, "a", "", nil); err == nil {
		t.Fatal("accepted foreign thread")
	}
	if _, err := svc.SaveGenerated(ctx, alice, thread, "a", "", make([]byte, 13)); err == nil || len(store) != 0 {
		t.Fatal("accepted oversized file")
	}
	file, err := svc.SaveGenerated(ctx, alice, thread, "../out.html", "text/html", []byte("<script>"))
	if err != nil || file.GetName() != "out.html" || file.GetDownloadUrl() != route+"/"+file.GetId() {
		t.Fatalf("%v: %v", file, err)
	}
	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, file.GetDownloadUrl(), nil))
		return w
	}
	if w := get(); w.Code != 200 || w.Body.String() != "<script>" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") || w.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("unsafe download: %v", w)
	}
	// Even a mismatched legacy attachment row must not grant access to another user's chat.
	bad, err := q.CreateAttachment(ctx, db.CreateAttachmentParams{OwnerID: pg(bob), ThreadID: pg(thread), S3Key: "wrong-owner", ContentType: "text/plain"})
	if err != nil {
		t.Fatal(err)
	}
	owner = bob
	if w := get(); w.Code != 404 {
		t.Fatalf("foreign download: %d", w.Code)
	}
	file.DownloadUrl = route + "/" + fromPG(bad.ID).String()
	if w := get(); w.Code != 404 {
		t.Fatalf("foreign chat download: %d", w.Code)
	}
}

func TestUploadAndDelivery(t *testing.T) {
	ctx := t.Context()
	q := db.New(newTestDB(t))
	alice, thread := testThread(t, q)
	bob, otherThread := testThread(t, q)
	owner := alice
	fake := make(fakeStore)
	svc := New(Config{Queries: q, Store: fake, InlineLimit: 5, MaxSizeBytes: 11,
		Identity: func(context.Context) (uuid.UUID, error) { return owner, nil }})
	mux := http.NewServeMux()
	svc.RegisterHTTP(mux)

	if w := upload(t, mux, otherThread, "hello"); w.Code != http.StatusNotFound {
		t.Fatalf("foreign upload = %d: %s", w.Code, w.Body)
	}
	if w := upload(t, mux, thread, strings.Repeat("x", 12)); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload = %d: %s", w.Code, w.Body)
	}
	if len(fake) != 0 {
		t.Fatal("rejected uploads wrote to storage")
	}
	var ids []uuid.UUID
	for _, content := range []string{"hello", "hello world"} {
		w := upload(t, mux, thread, content)
		if w.Code != http.StatusCreated {
			t.Fatalf("upload = %d: %s", w.Code, w.Body)
		}
		var resp uploadResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		id := uuid.MustParse(resp.ID)
		ids = append(ids, id)
		get := func() *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, resp.DownloadURL, nil))
			return w
		}
		if w := get(); w.Code != http.StatusOK || w.Body.String() != content {
			t.Fatalf("download = %d: %s", w.Code, w.Body)
		}
		owner = bob
		if w := get(); w.Code != http.StatusNotFound {
			t.Fatalf("foreign download = %d: %s", w.Code, w.Body)
		}
		owner = alice
	}
	// Deliver in caller order, independently of creation order.
	atts, files, err := svc.Resolve(ctx, alice, thread, []uuid.UUID{ids[1], ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].URL != "https://objects.example/"+atts[0].S3Key ||
		files[0].Bytes != nil || string(files[1].Bytes) != "hello" || files[1].URL != "" {
		t.Fatalf("unexpected delivery: %+v", files)
	}
	if _, _, err := svc.Resolve(ctx, bob, thread, ids); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("foreign resolve: %v", err)
	}
	if err := fake.Remove(ctx, atts[0].S3Key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Resolve(ctx, alice, thread, ids); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expired resolve: %v", err)
	}
	att, err := q.GetAttachment(ctx, db.GetAttachmentParams{ID: pg(ids[1]), OwnerID: pg(alice)})
	if err != nil || !att.Expired {
		t.Fatalf("expected expired row, got %v (%v)", att, err)
	}
}

type fakeStore map[string][]byte

func (f fakeStore) Put(_ context.Context, key, _ string, body io.Reader, _ int64) error {
	data, err := io.ReadAll(body)
	if err == nil {
		f[key] = data
	}
	return err
}

func (f fakeStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := f.Head(ctx, key); err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(f[key])), nil
}

func (f fakeStore) Head(_ context.Context, key string) error {
	if _, ok := f[key]; !ok {
		return ErrObjectMissing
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

type failedUploadReader struct{}

func (failedUploadReader) Read([]byte) (int, error) {
	return 0, errors.New("temporary storage unavailable")
}

func TestUploadLogsMultipartParseFailure(t *testing.T) {
	var logs bytes.Buffer
	svc := New(Config{Store: fakeStore{}, Identity: func(context.Context) (uuid.UUID, error) { return uuid.New(), nil }, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	req := httptest.NewRequest(http.MethodPost, route, failedUploadReader{})
	req.Header.Set("Content-Type", "multipart/form-data; boundary=example")
	w := httptest.NewRecorder()
	svc.handleUpload(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(logs.String(), "temporary storage unavailable") || !strings.Contains(logs.String(), "WARN") {
		t.Fatalf("status=%d logs=%q", w.Code, logs.String())
	}
}
