package notify

import (
	"context"
	"errors"
	"fmt"
	"github.com/riverqueue/river"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

func newNotifyDB(t *testing.T) (*pgxpool.Pool, *db.Queries) {
	t.Helper()
	dsn := os.Getenv("HARNESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set HARNESS_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "notify_" + uuid.NewString()[:8]
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); admin.Close() })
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
	return pool, db.New(pool)
}

func TestRiverDelivery(t *testing.T) {
	ctx := context.Background()
	pool, queries := newNotifyDB(t)
	user, err := queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: uuid.NewString(), DisplayName: "test", Email: "test@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: pgtype.UUID{Bytes: user.ID.Bytes, Valid: true}, Channels: []byte(`{"ntfy":{"enabled":true,"destination":"topic"}}`), EventMatrix: []byte(`{"approval_needed":["ntfy"],"run_failed":["ntfy"],"run_finished":["ntfy"]}`), QuietHours: []byte(`{"enabled":true,"start":"00:00","end":"23:59","time_zone":"UTC"}`)})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Get("Title") }))
	defer srv.Close()
	jobs := worker.NewRegistry()
	s := &Service{queries: queries, jobs: jobs, defaultTopic: "topic", channels: map[string]Channel{"ntfy": &Ntfy{Server: srv.URL}}}
	worker.RegisterWorker(jobs, &deliveryWorker{service: s})
	if err = jobs.Build(ctx, pool, &worker.Config{}); err != nil {
		t.Fatal(err)
	}
	// Use a quiet interval guaranteed to include the current UTC time.
	now := time.Now().UTC()
	start := now.Add(-time.Hour).Format("15:04")
	end := now.Add(time.Hour).Format("15:04")
	_, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: user.ID, Channels: []byte(`{"ntfy":{"enabled":true,"destination":"topic"}}`), EventMatrix: []byte(`{"approval_needed":["ntfy"],"run_failed":["ntfy"],"run_finished":["ntfy"]}`), QuietHours: []byte(fmt.Sprintf(`{"enabled":true,"start":%q,"end":%q,"time_zone":"UTC"}`, start, end))})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.deliver(ctx, JobArgs{UserID: uuid.UUID(user.ID.Bytes), Event: RunFinishedEvent}, nil); err == nil {
		t.Fatal("non-urgent notification was not deferred")
	}
	if err := s.deliver(ctx, JobArgs{UserID: uuid.UUID(user.ID.Bytes), Event: ApprovalNeededEvent, Message: Message{Title: "approval"}}, nil); err != nil {
		t.Fatal(err)
	}
	if title := <-got; title != "approval" {
		t.Fatal(title)
	}
	if err = s.Notify(ctx, uuid.UUID(user.ID.Bytes), RunFailedEvent, Message{Title: "failure"}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- jobs.Start(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if err := jobs.Client().Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	select {
	case title := <-got:
		if title != "failure" {
			t.Fatal(title)
		}
	case <-time.After(10 * time.Second):
		t.Fatal(fmt.Errorf("job was not delivered"))
	}
}

func TestPushoverDelivery(t *testing.T) {
	ctx := context.Background()
	_, queries := newNotifyDB(t)
	newUser := func(admin bool, channels string) uuid.UUID {
		u, err := queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: uuid.NewString(), Username: uuid.NewString(), DisplayName: "u", Email: "u@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		if err = queries.SetUserAdmin(ctx, db.SetUserAdminParams{ID: u.ID, IsAdmin: admin}); err != nil {
			t.Fatal(err)
		}
		if channels != "" {
			if _, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: u.ID, Channels: []byte(channels), EventMatrix: []byte(`{}`), QuietHours: []byte(`{}`)}); err != nil {
				t.Fatal(err)
			}
		}
		return uuid.UUID(u.ID.Bytes)
	}
	var keys []string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		keys = append(keys, r.PostForm.Get("user"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer srv.Close()
	service := func(forAll bool) *Service {
		return &Service{queries: queries, publicURL: "https://app.test", pushoverToken: "t", defaultPushoverKey: "owner", pushoverForAll: forAll,
			channels: map[string]Channel{"ntfy": &Ntfy{Server: srv.URL}, "pushover": &Pushover{URL: srv.URL}}}
	}
	admin := newUser(true, "")
	member := newUser(false, "")
	own := newUser(false, `{"pushover":{"enabled":true,"destination":"member-key"}}`)
	ownApp := newUser(false, `{"pushover":{"enabled":true,"destination":"member-key","token":"member-app"}}`)
	msg := Message{Title: "Approval needed", Body: "b", Priority: 4}
	deliver := func(s *Service, id uuid.UUID, event Event) []string {
		keys = nil
		if err := s.deliver(ctx, JobArgs{UserID: id, Event: event, Message: msg}, nil); err != nil {
			t.Fatal(err)
		}
		return keys
	}
	for _, tt := range []struct {
		name   string
		forAll bool
		user   uuid.UUID
		event  Event
		want   []string
	}{
		{"admin gets the default key", false, admin, ApprovalNeededEvent, []string{"owner"}},
		{"failed runs too", false, admin, RunFailedEvent, []string{"owner"}},
		{"finished is not a default route", false, admin, RunFinishedEvent, nil},
		{"member without key gets nothing", false, member, ApprovalNeededEvent, nil},
		{"member with DEFAULT_FOR_ALL", true, member, ApprovalNeededEvent, []string{"owner"}},
		{"member with own key", false, own, ApprovalNeededEvent, []string{"member-key"}},
	} {
		if got := deliver(service(tt.forAll), tt.user, tt.event); !slices.Equal(got, tt.want) {
			t.Errorf("%s: keys %v want %v", tt.name, got, tt.want)
		}
	}

	// TestNotification: same key rule, and a user without any key is told the channel is not configured.
	keys = nil
	if err := service(false).Test(ctx, admin, "pushover"); err != nil || !slices.Equal(keys, []string{"owner"}) {
		t.Errorf("admin test: %v %v", err, keys)
	}
	keys = nil
	if err := service(false).Test(ctx, own, "pushover"); err != nil || !slices.Equal(keys, []string{"member-key"}) {
		t.Errorf("own-key test: %v %v", err, keys)
	}
	if err := service(false).Test(ctx, member, "pushover"); err == nil {
		t.Error("member without key must not be able to test with the owner's key")
	}

	// Fully per-user: with no operator fallback token the owner's account is never involved, and a user
	// needs both their own application token and user key.
	var tokens []string
	perUserSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		tokens = append(tokens, r.PostForm.Get("token")+"/"+r.PostForm.Get("user"))
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer perUserSrv.Close()
	perUser := func(fallback string) *Service {
		return &Service{queries: queries, publicURL: "https://app.test", pushoverToken: fallback, defaultPushoverKey: "owner",
			channels: map[string]Channel{"pushover": &Pushover{URL: perUserSrv.URL}}}
	}
	for _, tt := range []struct {
		name     string
		fallback string
		user     uuid.UUID
		want     []string
	}{
		{"own token and key", "", ownApp, []string{"member-app/member-key"}},
		{"own token beats the fallback", "t", ownApp, []string{"member-app/member-key"}},
		{"key without token, no fallback", "", own, nil},
		{"key without token uses the fallback", "t", own, []string{"t/member-key"}},
		{"admin without credentials, no fallback", "", admin, nil},
		{"member without credentials", "", member, nil},
	} {
		tokens = nil
		if err := perUser(tt.fallback).deliver(ctx, JobArgs{UserID: tt.user, Event: ApprovalNeededEvent, Message: msg}, nil); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if !slices.Equal(tokens, tt.want) {
			t.Errorf("%s: token/key %v want %v", tt.name, tokens, tt.want)
		}
	}
	if err := perUser("").Test(ctx, own, "pushover"); err == nil {
		t.Error("a key without an application token must not be testable when there is no fallback")
	}
	tokens = nil
	if err := perUser("").Test(ctx, ownApp, "pushover"); err != nil || !slices.Equal(tokens, []string{"member-app/member-key"}) {
		t.Errorf("own-token test: %v %v", err, tokens)
	}

	// Failure classification: 5xx is retried, 4xx is cancelled.
	status = http.StatusInternalServerError
	err := service(false).deliver(ctx, JobArgs{UserID: admin, Event: ApprovalNeededEvent, Message: msg}, nil)
	var cancel *river.JobCancelError
	if err == nil || errors.As(err, &cancel) {
		t.Errorf("5xx must be retried: %v", err)
	}
	status = http.StatusBadRequest
	err = service(false).deliver(ctx, JobArgs{UserID: admin, Event: ApprovalNeededEvent, Message: msg}, nil)
	if !errors.As(err, &cancel) {
		t.Errorf("4xx must cancel the job: %v", err)
	}
}

// A transient failure on one channel retries the job, but the channels that already succeeded must not
// be sent again: the delivered list is recorded as the job's output and survives the failed attempt.
func TestRetryDoesNotResendDeliveredChannels(t *testing.T) {
	ctx := context.Background()
	pool, queries := newNotifyDB(t)
	u, err := queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: uuid.NewString(), DisplayName: "u", Email: "u@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err = queries.SetUserAdmin(ctx, db.SetUserAdminParams{ID: u.ID, IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: u.ID, Channels: []byte(`{"ntfy":{"enabled":true,"destination":"topic"}}`), EventMatrix: []byte(`{}`), QuietHours: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	var ntfyCalls, pushoverCalls atomic.Int32
	ntfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ntfyCalls.Add(1) }))
	defer ntfySrv.Close()
	pushoverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if pushoverCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError) // the first attempt fails transiently
			return
		}
		_, _ = w.Write([]byte(`{"status":1}`))
	}))
	defer pushoverSrv.Close()
	jobs := worker.NewRegistry()
	s := &Service{queries: queries, jobs: jobs, defaultTopic: "topic", pushoverToken: "t", defaultPushoverKey: "owner",
		channels: map[string]Channel{"ntfy": &Ntfy{Server: ntfySrv.URL}, "pushover": &Pushover{URL: pushoverSrv.URL}}}
	worker.RegisterWorker(jobs, &deliveryWorker{service: s})
	if err = jobs.Build(ctx, pool, &worker.Config{}); err != nil {
		t.Fatal(err)
	}
	if err = s.Notify(ctx, uuid.UUID(u.ID.Bytes), ApprovalNeededEvent, Message{Title: "Approval needed", Body: "b", Priority: 4}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- jobs.Start(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if err := jobs.Client().Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(15 * time.Second)
	for pushoverCalls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if pushoverCalls.Load() < 2 {
		t.Fatal("the failed channel was not retried")
	}
	if n := ntfyCalls.Load(); n != 1 {
		t.Fatalf("ntfy was sent %d times; a retry must not re-send a delivered channel", n)
	}
}

// TestSavedSettingsApply feeds settings in the shape the settings API stores them (Settings.Encode, every event
// present) through delivery: the matrix picks the events, quiet hours hold back all but approvals and failures.
func TestSavedSettingsApply(t *testing.T) {
	ctx := context.Background()
	_, queries := newNotifyDB(t)
	user, err := queries.CreateUser(ctx, db.CreateUserParams{KeycloakSubject: uuid.NewString(), DisplayName: "t", Email: "t@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	// A window that is always on in UTC for any "now" except 23:59 itself is flaky, so build one around now.
	now := time.Now().UTC()
	saved := Settings{
		Channels: map[string]ChannelSettings{"ntfy": {Enabled: true, Destination: "topic"}, "pushover": {Enabled: false}},
		Matrix: map[Event][]string{
			ApprovalNeededEvent: {"ntfy"}, RunFailedEvent: {}, RunFinishedEvent: {"ntfy"}, PRMergedEvent: {"ntfy"}, WeeklySummaryEvent: {},
		},
		Quiet: QuietHours{Enabled: true, Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(time.Hour).Format("15:04"), TimeZone: "UTC"},
	}
	if err = saved.Quiet.Validate(); err != nil {
		t.Fatal(err)
	}
	channels, matrix, quiet, err := saved.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: user.ID, Channels: channels, EventMatrix: matrix, QuietHours: quiet}); err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent.Add(1) }))
	defer srv.Close()
	s := &Service{queries: queries, defaultTopic: "fallback", channels: map[string]Channel{"ntfy": &Ntfy{Server: srv.URL}}}
	uid := uuid.UUID(user.ID.Bytes)
	deliver := func(e Event) error {
		return s.deliver(ctx, JobArgs{UserID: uid, Event: e, Message: Message{Title: "x"}}, nil)
	}

	if err = deliver(ApprovalNeededEvent); err != nil || sent.Load() != 1 {
		t.Fatalf("approval must pass quiet hours: err=%v sent=%d", err, sent.Load())
	}
	if err = deliver(RunFailedEvent); err != nil || sent.Load() != 1 {
		t.Fatalf("run_failed is routed nowhere in the saved matrix: err=%v sent=%d", err, sent.Load())
	}
	if err = deliver(WeeklySummaryEvent); err != nil || sent.Load() != 1 {
		t.Fatalf("weekly_usage is routed nowhere: err=%v sent=%d", err, sent.Load())
	}
	// Routed, but inside quiet hours: snoozed until the window ends, nothing sent.
	var snooze *river.JobSnoozeError
	if err = deliver(RunFinishedEvent); !errors.As(err, &snooze) || sent.Load() != 1 {
		t.Fatalf("run_finished must be snoozed during quiet hours: err=%v sent=%d", err, sent.Load())
	}
	// Outside quiet hours the routed event goes out.
	saved.Quiet = QuietHours{Enabled: true, Start: now.Add(2 * time.Hour).Format("15:04"), End: now.Add(3 * time.Hour).Format("15:04"), TimeZone: "UTC"}
	channels, matrix, quiet, _ = saved.Encode()
	if _, err = queries.UpsertNotificationSettings(ctx, db.UpsertNotificationSettingsParams{UserID: user.ID, Channels: channels, EventMatrix: matrix, QuietHours: quiet}); err != nil {
		t.Fatal(err)
	}
	if err = deliver(RunFinishedEvent); err != nil || sent.Load() != 2 {
		t.Fatalf("run_finished outside quiet hours: err=%v sent=%d", err, sent.Load())
	}
}
