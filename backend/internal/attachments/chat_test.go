package attachments

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

func TestChatAttachments(t *testing.T) {
	ctx := t.Context()
	pool := newTestDB(t)
	q := db.New(pool)
	owner, _ := testThread(t, q)
	store := &interruptibleStore{fakeStore: make(fakeStore)}
	files := New(Config{Queries: q, Store: store})
	models := &modelSender{}
	agents := testAgents{
		"text-only":  {"TEXT", "text/plain"},
		"file-agent": {"text", "text/csv"},
	}
	runner := &agentRunner{}
	service := chats.New(chats.Config{
		Pool: pool, Attachments: files, Models: models,
		Identity: func(context.Context) (chats.Identity, error) {
			return chats.Identity{UserID: owner, Token: func() (string, error) { return "test-token", nil }}, nil
		},
		Agents: func() chats.Agents { return agents },
		Runner: func() chats.Runner { return runner },
	}, nil)

	create := func(target *harnessv1.Target) (string, *harnessv1.Part) {
		t.Helper()
		res, err := service.CreateChat(ctx, connect.NewRequest(&harnessv1.CreateChatRequest{Target: target}))
		if err != nil {
			t.Fatal(err)
		}
		id := res.Msg.GetChat().GetId()
		att, err := q.CreateAttachment(ctx, db.CreateAttachmentParams{
			OwnerID: pg(owner), ThreadID: pg(uuid.MustParse(id)), S3Key: id,
			Name: "test.csv", ContentType: "text/csv", SizeBytes: 3,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Put(ctx, id, "text/csv", strings.NewReader("a,b"), 3); err != nil {
			t.Fatal(err)
		}
		return id, &harnessv1.Part{Content: &harnessv1.Part_File{File: &harnessv1.Attachment{Id: fromPG(att.ID).String()}}}
	}
	send := func(id string, parts ...*harnessv1.Part) error {
		_, err := service.SendMessage(ctx, connect.NewRequest(&harnessv1.SendMessageRequest{ChatId: id, Parts: parts}))
		return err
	}
	history := func(id string) []*harnessv1.Message {
		t.Helper()
		res, err := service.GetChat(ctx, connect.NewRequest(&harnessv1.GetChatRequest{ChatId: id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetMessages()
	}
	model := &harnessv1.Target{Target: &harnessv1.Target_Model{Model: &harnessv1.ModelTarget{ModelId: "test-model"}}}
	agent := func(name string) *harnessv1.Target {
		return &harnessv1.Target{Target: &harnessv1.Target_Agent{Agent: &harnessv1.AgentTarget{Name: name}}}
	}
	refused := func(id string, parts ...*harnessv1.Part) {
		t.Helper()
		if err := send(id, parts...); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "does not accept file attachments") {
			t.Fatalf("expected file mode refusal: %v", err)
		}
		if len(history(id)) != 0 || len(runner.turns) != 0 || len(models.turns) != 0 {
			t.Fatal("a refused turn was stored or dispatched")
		}
	}

	id, part := create(agent("text-only"))
	refused(id, part)
	id, part = create(model)
	refused(id, &harnessv1.Part{Content: &harnessv1.Part_Text{Text: "@text-only read this"}}, part)

	agentID, agentPart := create(agent("file-agent"))
	if err := send(agentID, agentPart); err != nil || len(runner.turns) != 1 || string(runner.turns[0].Files[0].Bytes) != "a,b" {
		t.Fatalf("file-capable agent turn: %v, %d sends", err, len(runner.turns))
	}
	if err := send(id, part); err != nil || len(models.turns) != 1 || string(models.turns[0].Files[0].Bytes) != "a,b" {
		t.Fatalf("model turn: %v, %d sends", err, len(models.turns))
	}
	storedFile := func() *harnessv1.Attachment {
		t.Helper()
		all := history(id)
		if len(all) != 1 || len(all[0].GetParts()) != 1 {
			t.Fatalf("expected one file-only message, got %v", all)
		}
		return all[0].GetParts()[0].GetFile()
	}
	store.offline = true
	if file := storedFile(); file.GetExpired() || file.GetDownloadUrl() == "" {
		t.Fatalf("storage outage changed availability: %v", file)
	}
	if err := send(id, part); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("expected storage outage refusal: %v", err)
	}
	store.offline = false
	delete(store.fakeStore, id)
	if file := storedFile(); !file.GetExpired() || file.GetDownloadUrl() != "" {
		t.Fatalf("missing object still appears downloadable: %v", file)
	}
	record, err := q.GetAttachment(ctx, db.GetAttachmentParams{
		ID: pg(uuid.MustParse(part.GetFile().GetId())), OwnerID: pg(owner),
	})
	if err != nil || !record.Expired {
		t.Fatalf("expiry not persisted: %v (%v)", record.Expired, err)
	}
	if err := send(id, part); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "has expired") {
		t.Fatalf("expected expired file refusal: %v", err)
	}
	if len(models.turns) != 1 {
		t.Fatal("refused file was dispatched to the model")
	}
}

type modelSender struct{ turns []chats.ModelTurn }

func (s *modelSender) SendModelTurn(_ context.Context, turn chats.ModelTurn) error {
	s.turns = append(s.turns, turn)
	return nil
}

type agentRunner struct{ turns []a2a.Turn }

func (r *agentRunner) Send(_ context.Context, turn a2a.Turn) (*a2a.Run, error) {
	r.turns = append(r.turns, turn)
	return nil, nil
}

func (*agentRunner) Cancel(context.Context, uuid.UUID, uuid.UUID, string) error { return nil }

type testAgents map[string][]string

func (a testAgents) Lookup(_ context.Context, name string) (catalog.Entry, error) {
	if _, ok := a[name]; !ok {
		return catalog.Entry{}, catalog.ErrNotFound
	}
	return catalog.Entry{Name: name, Ready: true}, nil
}

func (a testAgents) LookupWithCard(ctx context.Context, name string, token a2a.TokenSource) (catalog.Entry, error) {
	value, err := token(ctx)
	if err != nil || value != "test-token" {
		return catalog.Entry{}, errors.New("expected the caller's card token")
	}
	entry, err := a.Lookup(ctx, name)
	entry.AcceptedInput = a[name]
	return entry, err
}

type interruptibleStore struct {
	fakeStore
	offline bool
}

func (s *interruptibleStore) Head(ctx context.Context, key string) error {
	if s.offline {
		return errors.New("storage unavailable")
	}
	return s.fakeStore.Head(ctx, key)
}

func (s *interruptibleStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if s.offline {
		return nil, errors.New("storage unavailable")
	}
	return s.fakeStore.Get(ctx, key)
}
