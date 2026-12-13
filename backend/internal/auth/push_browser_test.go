package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/worker"
)

// TestPushBrowserFixture is started by Playwright when a test database is available.
// It uses the real InboxService, CSRF check and session middleware; the agent is a stub.
func TestPushBrowserFixture(t *testing.T) {
	if os.Getenv("HARNESS_PUSH_BROWSER_FIXTURE") != "1" {
		t.Skip("started by Playwright")
	}
	d, store := testStore(t)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	owner, err := store.UpsertUser(ctx, "push-browser", "test-user", "Test User", "")
	if err != nil {
		t.Fatal(err)
	}
	var chatID, taskID, approvalID uuid.UUID
	err = d.Pool.QueryRow(ctx, `INSERT INTO threads (owner_id, target_kind, agent_name, target)
		VALUES ($1, 'AGENT', 'fixture-agent', '{}') RETURNING id`, owner).Scan(&chatID)
	if err != nil {
		t.Fatal(err)
	}
	err = d.Pool.QueryRow(ctx, `INSERT INTO tasks (owner_id, thread_id, a2a_task_id, a2a_context_id, state)
		VALUES ($1, $2, 'fixture-task', 'fixture-context', 'INPUT_REQUIRED') RETURNING id`, owner, chatID).Scan(&taskID)
	if err != nil {
		t.Fatal(err)
	}
	err = d.Pool.QueryRow(ctx, `INSERT INTO approvals (task_id, owner_id, requesting_agent, tools, expires_at)
		VALUES ($1, $2, 'fixture-agent', '[{"id":"test-tool","name":"Test tool"}]', now() + interval '1 hour') RETURNING id`,
		taskID, owner).Scan(&approvalID)
	if err != nil {
		t.Fatal(err)
	}
	deps := app.Deps{DB: d, Mode: "api", Jobs: worker.NewRegistry()}
	reg := app.NewRegistry(deps)
	csrf, err := CSRF("http://localhost:4173")
	if err != nil {
		t.Fatal(err)
	}
	state := &serverState{store: store, settings: Settings{IdleTimeout: time.Hour, MaxAge: time.Hour}}
	reg.Middleware(csrf)
	reg.Middleware(state.middleware)
	mod := approvals.NewModule(
		approvals.WithResponder(func() approvals.Responder { return browserResponder{} }),
		approvals.WithHandlerOptions(connect.WithInterceptors(Interceptor())),
		approvals.WithIdentity(func(ctx context.Context) (approvals.Identity, error) {
			user, _ := FromContext(ctx)
			id, err := uuid.Parse(user.ID)
			return approvals.Identity{UserID: id, Token: func() (string, error) { return AccessToken(ctx) }}, err
		}),
	)
	if err := mod.Register(ctx, deps, reg); err != nil {
		t.Fatal(err)
	}
	reg.Route("POST /api/test-push/session", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, hash, err := NewSessionID()
		if err == nil {
			expiry := time.Now().Add(time.Hour)
			err = store.Create(r.Context(), hash, owner, TokenSet{AccessToken: "fixture-access", Expiry: expiry}, expiry)
		}
		if err != nil {
			http.Error(w, "failed to create test session", http.StatusInternalServerError)
			return
		}
		http.SetCookie(w, SessionCookie(cookie, time.Hour))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]uuid.UUID{"approvalId": approvalID, "chatId": chatID})
	}), true)
	server := &http.Server{Addr: "127.0.0.1:4174", Handler: reg.Handler("api"), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

type browserResponder struct{ approvals.Responder }

func (browserResponder) RespondToolApproval(_ context.Context, _, _ uuid.UUID, taskID, token string, decisions []a2ahttp.ToolDecision) (*a2ahttp.Run, error) {
	if taskID != "fixture-task" || token != "fixture-access" || len(decisions) != 1 ||
		decisions[0].ID != "test-tool" || !decisions[0].Approved {
		return nil, errors.New("unexpected agent decision")
	}
	return nil, nil
}
