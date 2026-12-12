package automations

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials/preflight"
)

type fakeStore struct {
	cat   *credentials.Catalog
	state credentials.State
	err   error
}

func (f *fakeStore) Catalog() *credentials.Catalog { return f.cat }

func (f *fakeStore) List(context.Context, uuid.UUID) ([]credentials.AppStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []credentials.AppStatus
	for _, a := range f.cat.Apps() {
		out = append(out, credentials.AppStatus{App: a, State: f.state})
	}
	return out, nil
}

func (e *env) withStore(state credentials.State, off bool) *fakeStore {
	e.t.Helper()
	cat, err := credentials.ParseCatalog([]byte(`
apps:
  - id: firefly
    name: Firefly III
    description: finance
    credentialType: TOKEN
    mcpServers: [firefly-user]
    test: {url: "https://firefly.example/api/v1/about/user"}
`))
	if err != nil {
		e.t.Fatal(err)
	}
	f := &fakeStore{cat: cat, state: state}
	e.conn = preflight.New(func() preflight.Credentials {
		if off {
			return nil
		}
		return f
	}, slog.New(slog.DiscardHandler))
	return f
}

func fireflyAutomation(name string) *harnessv1.Automation {
	a := webhookAuto(name)
	a.Target = &harnessv1.AgentTarget{Name: "firefly"}
	return a
}

func (e *env) runFirefly(owner Identity) (failed bool, reason string) {
	e.t.Helper()
	a, _ := e.create(owner, fireflyAutomation("weekly-spend"))
	r, _, err := e.svc.trigger(context.Background(), mustAutomation(e.t, e, a.Id), "k-"+uuid.NewString(), "Webhook", []byte(emptyAlert))
	if err != nil {
		e.t.Fatal(err)
	}
	e.execute(r, emptyAlert)
	got := e.run(r.ID.Bytes)
	return got.State == runFailed, got.Error
}

func TestRunFailsWhenTheOwnerHasNotConnectedTheApp(t *testing.T) {
	for name, tc := range map[string]struct {
		state credentials.State
		want  string
	}{
		"not connected": {credentials.StateNotConnected, "Connect Firefly III to let the firefly agent use your account."},
		"expired":       {credentials.StateExpired, "Reconnect Firefly III"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.withStore(tc.state, false)
			owner := e.user("owner")
			failed, reason := e.runFirefly(owner)
			if !failed || !strings.Contains(reason, tc.want) || !strings.Contains(reason, "Connected apps") {
				t.Fatalf("failed = %v, reason = %q", failed, reason)
			}
			if len(e.runner.sent()) != 0 {
				t.Fatal("the agent was started without the owner's connection")
			}
			n := e.notes.all()
			if len(n) != 1 || n[0].kind != "failed" || n[0].owner != owner.UserID || !strings.Contains(n[0].title, "weekly-spend") || !strings.Contains(n[0].body, "Firefly III") {
				t.Fatalf("notifications = %+v", n)
			}
		})
	}
}

func TestRunStartsWhenConnectedOrTheCheckCannotRun(t *testing.T) {
	for name, setup := range map[string]func(*env){
		"connected":      func(e *env) { e.withStore(credentials.StateConnected, false) },
		"store disabled": func(e *env) { e.withStore(credentials.StateNotConnected, true) },
		"lookup fails":   func(e *env) { e.withStore(credentials.StateNotConnected, false).err = errors.New("db down") },
		"no checker":     func(e *env) { e.conn = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			setup(e)
			failed, reason := e.runFirefly(e.user("owner"))
			if failed || len(e.runner.sent()) != 1 {
				t.Fatalf("failed = %v (%q), sent %d", failed, reason, len(e.runner.sent()))
			}
		})
	}
}
