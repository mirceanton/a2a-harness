package shares

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	v1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/attachments"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/proto"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL for PostgreSQL integration tests")
	}
	ctx := t.Context()
	admin := must(pgxpool.New(ctx, dsn))
	t.Cleanup(admin.Close)
	schema := "shares_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	must(admin.Exec(ctx, "CREATE SCHEMA "+schema))
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u := must(url.Parse(dsn))
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	check(t, database.Migrate(ctx, u.String(), "up"))
	pool := must(pgxpool.New(ctx, u.String()))
	t.Cleanup(pool.Close)
	return pool
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type objects struct{ attachments.Store }

func (objects) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("file bytes")), nil
}

func registerServices(t *testing.T, pool *pgxpool.Pool) (*httptest.Server, *auth.Store) {
	t.Helper()
	discovery := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys",
		})
	}))
	t.Cleanup(discovery.Close)
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	t.Setenv("HARNESS_OIDC_ISSUER", discovery.URL)
	t.Setenv("HARNESS_OIDC_CLIENT_ID", "harness")
	t.Setenv("HARNESS_OIDC_CLIENT_SECRET", "test")
	t.Setenv("HARNESS_OIDC_REDIRECT_URL", "https://harness.example/api/auth/callback")
	t.Setenv("HARNESS_SESSION_KEY", key)
	t.Setenv("HARNESS_SESSION_KEYS_OLD", "")
	q := db.New(pool)
	deps := app.Deps{Mode: "api", DB: &database.Database{Pool: pool, Queries: q},
		Config: &config.Config{}, Logger: slog.New(slog.DiscardHandler)}
	reg := app.NewRegistry(deps)
	check(t, auth.NewModule().Register(t.Context(), deps, reg))
	attachmentModule := &attachments.Module{Service: attachments.New(attachments.Config{Queries: q, Store: objects{}})}
	check(t, (Module{Attachments: attachmentModule}).Register(t.Context(), deps, reg))
	server := httptest.NewServer(reg.Handler("api"))
	t.Cleanup(server.Close)
	ring := must(auth.NewKeyring("active", map[string]string{"active": key}))
	return server, auth.NewStore(q, ring)
}

func authenticated[T any](ctx context.Context, cookie string, msg *T) (context.Context, *T) {
	info, ok := connect.CallInfoForClientContext(ctx)
	if !ok {
		ctx, info = connect.NewClientContext(ctx)
	}
	info.RequestHeader().Set("Sec-Fetch-Site", "same-origin")
	if cookie != "" {
		info.RequestHeader().Set("Cookie", cookie)
	}
	return ctx, msg
}

func newSession(t *testing.T, store *auth.Store, name string) (pgtype.UUID, string) {
	t.Helper()
	id := must(store.UpsertUser(t.Context(), name, name, name, name+"@example.com"))
	sid, hash, err := auth.NewSessionID()
	check(t, err)
	expires := time.Now().Add(time.Hour)
	check(t, store.Create(t.Context(), hash, id, auth.TokenSet{Expiry: expires}, expires))
	return id, auth.SessionCookieName + "=" + sid
}

func expectCode(t *testing.T, want connect.Code, err error) {
	t.Helper()
	if connect.CodeOf(err) != want {
		t.Fatalf("want %v, got %v", want, err)
	}
}

func TestShareSnapshotAndRevocation(t *testing.T) {
	pool := testPool(t)
	server, sessions := registerServices(t, pool)
	client := harnessv1connect.NewShareServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL+"/api", connecthttp.WithReadMaxBytes(0))))
	ctx := t.Context()
	owner, ownerCookie := newSession(t, sessions, "owner")
	_, viewerCookie := newSession(t, sessions, "viewer")
	thread := must(db.New(pool).CreateThread(ctx, db.CreateThreadParams{
		OwnerID: owner, TargetKind: "MODEL", Target: []byte("{}"), McpServerIds: []byte("[]"), Title: "Original title", Origin: "CHAT",
	}))
	chatID := uuid.UUID(thread.ID.Bytes).String()
	file := must(db.New(pool).CreateAttachment(ctx, db.CreateAttachmentParams{
		OwnerID: owner, ThreadID: thread.ID, S3Key: "object", Name: "private-file.txt", ContentType: "text/plain", SizeBytes: 10,
	}))
	fileID := uuid.UUID(file.ID.Bytes).String()
	foreignID := uuid.NewString()
	exec := func(sql string, args ...any) { must(pool.Exec(ctx, sql, args...)) }
	exec(`INSERT INTO messages(thread_id,author,content_parts) VALUES($1,'USER',$2)`, thread.ID,
		`[{"text":"Original message"},{"file":{"id":"`+fileID+`","name":"private-file.txt","downloadUrl":"/api/attachments/`+fileID+`"}}]`)
	task := must(db.New(pool).CreateTask(ctx, db.CreateTaskParams{
		OwnerID: owner, ThreadID: thread.ID, A2aTaskID: "task", A2aContextID: "private-context", State: "INPUT_REQUIRED",
	}))
	exec(`INSERT INTO approvals(task_id,owner_id,requesting_agent,title,state,expires_at,fingerprint,kind,tools,questions)
		VALUES($1,$2,'agent','pending-marker','PENDING',now()+interval '1 hour','pending','ASK_USER','[]','[{"question":"pending-question"}]'),
		($1,$2,'agent','decided-tool-marker','APPROVED',now(),'decided','TOOL_APPROVAL','[{"name":"private-tool","args":{"key":"approval-arg"}}]','[]')`, task.ID, owner)
	for _, ev := range []string{
		`{"toolCallStarted":{"id":"tool","toolName":"private-tool","arguments":{"value":"tool-arg"}}}`,
		`{"toolCallFinished":{"id":"tool","toolName":"private-tool","result":{"value":"tool-result"}}}`,
		`{"toolCallStarted":{"id":"pending-tool","toolName":"ask_user","arguments":{"value":"pending-question"}}}`,
		`{"approvalRequested":{"title":"pending-marker","state":"APPROVAL_STATE_PENDING"}}`,
		`{"subAgentFinding":{"agentName":"helper","parts":[{"text":"A finding"},{"file":{"id":"` + fileID + `"}},{"file":{"id":"` + foreignID + `","name":"unverified-file.txt"}}]}}`,
		`{"messageStarted":{"message":{"id":"draft","author":"MESSAGE_AUTHOR_AGENT"}}}`,
		`{"messageDelta":{"messageId":"draft","text":"old-chunk"}}`,
		`{"messageDelta":{"messageId":"draft","text":"current draft"}}`,
	} {
		exec(`INSERT INTO chat_events(thread_id,payload) VALUES ($1,$2)`, thread.ID, ev)
	}

	_, err := client.CreateShare(authenticated(ctx, viewerCookie, &v1.CreateShareRequest{ChatId: chatID}))
	expectCode(t, connect.CodeNotFound, err)
	_, err = client.ListShares(authenticated(ctx, viewerCookie, &v1.ListSharesRequest{ChatId: chatID}))
	expectCode(t, connect.CodeNotFound, err)
	create := func(options *v1.ShareOptions) *v1.Share {
		return must(client.CreateShare(authenticated(ctx, ownerCookie, &v1.CreateShareRequest{ChatId: chatID, Options: options}))).Share
	}
	defaultShare := create(nil)
	toolsOnly := create(&v1.ShareOptions{IncludeToolDetails: true})
	pendingOnly := create(&v1.ShareOptions{IncludePendingApprovals: true})
	full := create(&v1.ShareOptions{IncludeToolDetails: true, IncludePendingApprovals: true, IncludeAttachments: true})
	if defaultShare.Url != "/share/"+defaultShare.Id || uuid.MustParse(defaultShare.Id).Version() != 4 {
		t.Fatal("expected a random UUID link")
	}
	viewReq := &v1.GetSharedViewRequest{ShareId: full.Id}
	_, err = client.GetSharedView(authenticated(ctx, "", viewReq))
	expectCode(t, connect.CodeUnauthenticated, err)
	view := func(s *v1.Share) *v1.GetSharedViewResponse {
		callCtx, info := connect.NewClientContext(ctx)
		r := must(client.GetSharedView(authenticated(callCtx, viewerCookie, &v1.GetSharedViewRequest{ShareId: s.Id})))
		if info.ResponseHeader().Get("Cache-Control") != "private, no-store" {
			t.Fatal("snapshot must not be cached")
		}
		return r
	}
	raw := func(s *v1.Share) string {
		var data string
		check(t, pool.QueryRow(ctx, "SELECT snapshot::text FROM shares WHERE id=$1", s.Id).Scan(&data))
		return data
	}
	for _, tc := range []struct {
		share             *v1.Share
		present, excluded []string
	}{
		{defaultShare, []string{"Original message", "current draft", "Tool approval"}, []string{"pending-marker", "pending-question", "waitingForApproval", "private-file.txt", fileID, "private-tool", "tool-arg", "tool-result", "approval-arg", "old-chunk", "private-context"}},
		{toolsOnly, []string{"private-tool", "tool-arg", "tool-result", "approval-arg"}, []string{"pending-marker", "pending-question", "private-file.txt"}},
		{pendingOnly, []string{"pending-marker", "pending-question"}, []string{"private-tool", "tool-arg", "tool-result", "approval-arg", "private-file.txt"}},
		{full, []string{"private-file.txt", "tool-result", "pending-question"}, []string{"/api/attachments/", "old-chunk"}},
	} {
		// Check both persisted JSON and the decoded response; exclusions must
		// hold before serialization, including the IDs and nested fields.
		for _, data := range []string{raw(tc.share), view(tc.share).String()} {
			for _, text := range tc.present {
				if !strings.Contains(data, text) {
					t.Errorf("missing %q", text)
				}
			}
			for _, text := range append(tc.excluded, "unverified-file.txt", foreignID) {
				if strings.Contains(data, text) {
					t.Errorf("snapshot exposed %q", text)
				}
			}
		}
	}
	frozen := view(full)
	if !frozen.Chat.GetWaitingForApproval() || view(defaultShare).Chat.GetWaitingForApproval() {
		t.Fatal("snapshot approval indicator did not respect inclusion")
	}
	downloadURL := frozen.Messages[0].Parts[1].GetFile().GetDownloadUrl()
	download := func(path, cookie string, want int) {
		t.Helper()
		req := must(http.NewRequestWithContext(ctx, http.MethodGet, server.URL+path, nil))
		req.Header.Set("Cookie", cookie)
		resp := must(server.Client().Do(req))
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != want || resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("download status=%d, want %d (no-store)", resp.StatusCode, want)
		}
		if want == http.StatusOK && string(must(io.ReadAll(resp.Body))) != "file bytes" {
			t.Fatal("download did not return the included object's bytes")
		}
	}
	download(downloadURL, "", http.StatusUnauthorized)
	download(downloadURL, viewerCookie, http.StatusOK)
	download(strings.Replace(downloadURL, full.Id, defaultShare.Id, 1), viewerCookie, http.StatusNotFound)
	download(strings.Replace(downloadURL, fileID, uuid.NewString(), 1), viewerCookie, http.StatusNotFound)

	exec(`UPDATE threads SET title='Edited title' WHERE id=$1`, thread.ID)
	exec(`UPDATE messages SET content_parts='[{"text":"Edited message"}]' WHERE thread_id=$1`, thread.ID)
	exec(`INSERT INTO messages(thread_id,author,content_parts) VALUES($1,'USER','[{"text":"A later message"}]')`, thread.ID)
	exec(`UPDATE approvals SET state='APPROVED' WHERE task_id=$1`, task.ID)
	if !proto.Equal(frozen, view(full)) {
		t.Fatal("live edits leaked into the frozen share")
	}
	list := &v1.ListSharesRequest{ChatId: chatID, PageSize: 1}
	seen := map[string]bool{}
	for range 4 {
		p := must(client.ListShares(authenticated(ctx, ownerCookie, list)))
		if len(p.Shares) != 1 || seen[p.Shares[0].Id] {
			t.Fatal("listing did not page across distinct owner links")
		}
		seen[p.Shares[0].Id] = true
		list.PageToken = p.NextPageToken
	}
	if list.PageToken != "" {
		t.Fatal("unexpected next page")
	}
	revoke := &v1.RevokeShareRequest{ShareId: full.Id}
	_, err = client.RevokeShare(authenticated(ctx, viewerCookie, revoke))
	expectCode(t, connect.CodeNotFound, err)
	must(client.RevokeShare(authenticated(ctx, ownerCookie, revoke)))
	must(client.RevokeShare(authenticated(ctx, ownerCookie, revoke)))
	_, err = client.GetSharedView(authenticated(ctx, viewerCookie, viewReq))
	expectCode(t, connect.CodeNotFound, err)
	download(downloadURL, viewerCookie, http.StatusNotFound)
	if raw(full) != "{}" {
		t.Fatal("revocation left the snapshot in the shares row")
	}
	var grants int
	check(t, pool.QueryRow(ctx, `SELECT count(*) FROM share_attachments WHERE share_id=$1`, full.Id).Scan(&grants))
	if grants != 0 {
		t.Fatal("revocation left attachment grants")
	}
	listed := must(client.ListShares(authenticated(ctx, ownerCookie, &v1.ListSharesRequest{ChatId: chatID}))).Shares
	var revoked *v1.Share
	for _, share := range listed {
		if share.Id == full.Id {
			revoked = share
		}
	}
	if revoked.GetRevokedAt() == nil || revoked.GetUrl() != "" {
		t.Fatal("owner list didn't show the link as revoked")
	}
	audit := must(db.New(pool).ListAuditLogForSubject(ctx, db.ListAuditLogForSubjectParams{SubjectID: full.Id, SubjectType: "share", Limit: 5}))
	if len(audit) != 2 || audit[0].Action != "share.revoke" || audit[1].Action != "share.create" {
		t.Fatal("expected exactly one creation and revocation audit entry")
	}
}
