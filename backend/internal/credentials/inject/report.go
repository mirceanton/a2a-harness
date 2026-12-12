package inject

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
)

// Tester checks a user's stored token with the provider (credentials.Service.Test): a 401 there marks the app
// Expired, a 2xx confirms it, anything else changes nothing.
type Tester interface {
	Test(ctx context.Context, user uuid.UUID, appID string) (credentials.TestResult, error)
	Catalog() *credentials.Catalog
}

const (
	// recheckEvery bounds provider calls per user and app: a run that fails the same way on every turn tests once.
	recheckEvery = time.Minute
	testTimeout  = 20 * time.Second
)

// Reporter turns an upstream 401 on a user-mode MCP server (the agent's `upstream_unauthorized` error) into a
// provider check. The hook cannot see upstream answers, and the same code is also used when the gateway
// itself refuses the agent's token, so the report is never trusted by itself: only the provider's own 401
// to the stored token marks the app Expired.
type Reporter struct {
	tester Tester
	log    *slog.Logger
	now    func() time.Time

	mu   sync.Mutex
	last map[string]time.Time
	wg   sync.WaitGroup
}

// NewReporter creates the reporter.
func NewReporter(t Tester, logger *slog.Logger) *Reporter {
	if logger == nil {
		logger = slog.Default()
	}
	return &Reporter{tester: t, log: logger, now: time.Now, last: map[string]time.Time{}}
}

// OnChatError is the a2a tracker's chat error hook. It never blocks: the check runs in the background.
func (r *Reporter) OnChatError(_ context.Context, owner uuid.UUID, e *harnessv1.ChatError) {
	if e.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_UPSTREAM_UNAUTHORIZED || e.GetAppId() == "" {
		return // the model route's 401 carries no server
	}
	// The agent names the MCP server; accept an app id too.
	cat := r.tester.Catalog()
	app, ok := cat.ForServer(e.GetAppId())
	if !ok {
		if app, ok = cat.App(e.GetAppId()); !ok {
			return
		}
	}
	key := owner.String() + "/" + app.ID
	r.mu.Lock()
	if at, seen := r.last[key]; seen && r.now().Sub(at) < recheckEvery {
		r.mu.Unlock()
		return
	}
	r.last[key] = r.now()
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		// The run's own context may end with the run.
		ctx, cancel := context.WithTimeout(context.Background(), testTimeout)
		defer cancel()
		if _, err := r.tester.Test(ctx, owner, app.ID); err != nil && !errors.Is(err, credentials.ErrNotConnected) {
			r.log.Warn("connected app: checking a reported upstream 401 failed", "app", app.ID, "error", err)
		}
	}()
}

// Wait blocks until the checks started so far are done (tests, shutdown).
func (r *Reporter) Wait() { r.wg.Wait() }
