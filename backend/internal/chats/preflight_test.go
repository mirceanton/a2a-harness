package chats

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

const preflightCatalog = `
apps:
  - id: firefly
    name: Firefly III
    description: finance
    credentialType: TOKEN
    mcpServers: [firefly-user]
    test: {url: "https://firefly.example/api/v1/about/user"}
`

// fakeStore is the credential store behind the real pre-flight checker.
type fakeStore struct {
	cat   *credentials.Catalog
	state credentials.State
	err   error
	reads int
}

func (f *fakeStore) Catalog() *credentials.Catalog { return f.cat }

func (f *fakeStore) List(context.Context, uuid.UUID) ([]credentials.AppStatus, error) {
	f.reads++
	if f.err != nil {
		return nil, f.err
	}
	var out []credentials.AppStatus
	for _, a := range f.cat.Apps() {
		out = append(out, credentials.AppStatus{App: a, State: f.state})
	}
	return out, nil
}

// withStore turns the pre-flight on over a fake store in the given state; off leaves the store disabled.
func (e *env) withStore(state credentials.State, off bool) *fakeStore {
	e.t.Helper()
	cat, err := credentials.ParseCatalog([]byte(preflightCatalog))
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

// errorEvents returns the chat's stored error events.
func (e *env) errorEvents(user uuid.UUID, chat string) []*harnessv1.ChatError {
	e.t.Helper()
	var out []*harnessv1.ChatError
	for _, ev := range e.get(user, chat).Events {
		if ce := ev.GetError(); ce != nil {
			out = append(out, ce)
		}
	}
	return out
}

func TestAgentChatNotConnectedIsNotSentAndShowsTheConnectPrompt(t *testing.T) {
	e := newEnv(t, nil)
	store := e.withStore(credentials.StateNotConnected, false)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("firefly"))

	if _, err := e.send(alice, chat, "how much did I spend?"); err != nil {
		t.Fatalf("a refused turn still stores the message and answers OK: %v", err)
	}
	if len(e.stub.sent()) != 0 {
		t.Fatalf("the turn reached the agent: %q", e.stub.sent())
	}
	errs := e.errorEvents(alice, chat)
	if len(errs) != 1 {
		t.Fatalf("error events = %v", errs)
	}
	ce := errs[0]
	if ce.GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED || ce.GetAppId() != "firefly" || ce.GetServerId() != "firefly-user" ||
		ce.GetConnectUrl() != "/profile/apps?connect=firefly" || ce.GetMessage() != "Connect Firefly III to let the firefly agent use your account." {
		t.Fatalf("error = %v", ce)
	}
	if e.messageCount(chat) != 1 {
		t.Fatal("the user's message must stay so Retry can resend it")
	}
	// The chat is not busy: after connecting, the Retry (the same text again) goes through.
	store.state = credentials.StateConnected
	if _, err := e.send(alice, chat, "how much did I spend?"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	if got := strings.Join(e.stub.sent(), ","); got != "how much did I spend?" {
		t.Fatalf("sent after connecting = %q", got)
	}
}

func TestAgentChatConnectedIsSent(t *testing.T) {
	e := newEnv(t, nil)
	f := e.withStore(credentials.StateConnected, false)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("firefly"))
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	if got := strings.Join(e.stub.sent(), ","); got != "hello" {
		t.Fatalf("sent = %q", got)
	}
	if len(e.errorEvents(alice, chat)) != 0 || f.reads != 1 {
		t.Fatalf("errors = %v, store reads = %d", e.errorEvents(alice, chat), f.reads)
	}
}

func TestAgentChatExpiredIsBlocked(t *testing.T) {
	e := newEnv(t, nil)
	e.withStore(credentials.StateExpired, false)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("firefly"))
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatal(err)
	}
	errs := e.errorEvents(alice, chat)
	if len(e.stub.sent()) != 0 || len(errs) != 1 || errs[0].GetCode() != harnessv1.ChatErrorCode_CHAT_ERROR_CODE_NOT_CONNECTED ||
		!strings.HasPrefix(errs[0].GetMessage(), "Reconnect Firefly III") {
		t.Fatalf("sent = %q, errors = %v", e.stub.sent(), errs)
	}
}

func TestAgentWithoutUserModeServersSkipsTheCheck(t *testing.T) {
	e := newEnv(t, nil)
	f := e.withStore(credentials.StateNotConnected, false)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	if len(e.stub.sent()) != 1 || f.reads != 0 {
		t.Fatalf("sent = %q, store reads = %d", e.stub.sent(), f.reads)
	}
}

func TestModelChatWithAUserModeServerIsBlockedUntilConnected(t *testing.T) {
	models := &fakeModels{}
	e := newEnv(t, models)
	e.withStore(credentials.StateNotConnected, false)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, modelOf("model-a", "utils", "firefly-user"))
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatal(err)
	}
	errs := e.errorEvents(alice, chat)
	if len(models.turns) != 0 || len(errs) != 1 || errs[0].GetAppId() != "firefly" || errs[0].GetServerId() != "firefly-user" ||
		errs[0].GetMessage() != "Connect Firefly III to let this chat use your account." {
		t.Fatalf("model turns = %v, errors = %v", models.turns, errs)
	}

	// Only agent-mode servers selected: nothing to connect.
	chat2 := e.create(alice, modelOf("model-a", "utils", "exa"))
	if _, err := e.send(alice, chat2, "hello"); err != nil || len(models.turns) != 1 {
		t.Fatalf("err = %v, model turns = %d", err, len(models.turns))
	}
}

func TestStoreDisabledOrFailingNeverBlocks(t *testing.T) {
	for name, setup := range map[string]func(*env){
		"store disabled": func(e *env) { e.withStore(credentials.StateNotConnected, true) },
		"lookup fails":   func(e *env) { e.withStore(credentials.StateNotConnected, false).err = errors.New("db down") },
		"no checker":     func(e *env) { e.conn = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, nil)
			setup(e)
			alice := e.db.user(t, "alice")
			chat := e.create(alice, agentOf("firefly"))
			if _, err := e.send(alice, chat, "hello"); err != nil {
				t.Fatal(err)
			}
			e.finished(chat)
			if len(e.stub.sent()) != 1 || len(e.errorEvents(alice, chat)) != 0 {
				t.Fatalf("sent = %q, errors = %v", e.stub.sent(), e.errorEvents(alice, chat))
			}
		})
	}
}
