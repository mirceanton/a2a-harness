package chats

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

// fakeTitles records regeneration requests (the #54 seam).
type fakeTitles struct {
	mu      sync.Mutex
	owners  []uuid.UUID
	threads []uuid.UUID
	err     error
}

func (f *fakeTitles) RegenerateTitle(_ context.Context, owner, thread uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.owners = append(f.owners, owner)
	f.threads = append(f.threads, thread)
	return nil
}

func (f *fakeTitles) calls() (owners, threads []uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uuid.UUID(nil), f.owners...), append([]uuid.UUID(nil), f.threads...)
}

// listed flattens a ListChats response.
func listed(t *testing.T, e *env, user uuid.UUID, req *harnessv1.ListChatsRequest) []*harnessv1.Chat {
	t.Helper()
	resp, err := e.client.ListChats(as(context.Background(), user, req))
	if err != nil {
		t.Fatal(err)
	}
	var chats []*harnessv1.Chat
	for _, g := range resp.Groups {
		chats = append(chats, g.Chats...)
	}
	return chats
}

func (e *env) titleManual(t *testing.T, chat string) bool {
	t.Helper()
	var manual bool
	if err := e.db.pool.QueryRow(context.Background(), "SELECT title_manual FROM threads WHERE id=$1", uuid.MustParse(chat)).Scan(&manual); err != nil {
		t.Fatal(err)
	}
	return manual
}

func (e *env) titleRevision(t *testing.T, chat string) int64 {
	t.Helper()
	var rev int64
	if err := e.db.pool.QueryRow(context.Background(), "SELECT title_revision FROM threads WHERE id=$1", uuid.MustParse(chat)).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	return rev
}

// started creates a chat whose first message was accepted and whose turn ended.
func (e *env) started(t *testing.T, user uuid.UUID, msg string) string {
	t.Helper()
	chat := e.create(user, agentOf("cluster-doctor"))
	if _, err := e.send(user, chat, msg); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	return chat
}

func TestRenameChatSetsAManualTitle(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	ctx := context.Background()
	chat := e.started(t, alice, "the original question")

	before := e.titleRevision(t, chat)
	resp, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: chat, Title: "  My own title  "}))
	if err != nil || resp.Chat.Title != "My own title" || resp.Chat.Id != chat {
		t.Fatalf("rename: %v %v", resp, err)
	}
	if !e.titleManual(t, chat) {
		t.Fatal("a rename must mark the title manual so #54 does not overwrite it")
	}
	if e.titleRevision(t, chat) != before+1 {
		t.Fatal("a rename must bump title_revision so an in-flight generation cannot overwrite it")
	}
	if got := e.get(alice, chat).Chat.Title; got != "My own title" {
		t.Fatalf("GetChat title = %q", got)
	}
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{}); len(chats) != 1 || chats[0].Title != "My own title" {
		t.Fatalf("history = %v", chats)
	}

	for name, title := range map[string]string{"empty": "", "whitespace": "   "} {
		if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: chat, Title: title})); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s title: %v", name, err)
		}
	}
	long := strings.Repeat("é", maxTitleRunes+1)
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: chat, Title: long})); code(err) != connect.CodeInvalidArgument {
		t.Errorf("oversized title: %v", err)
	}
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: chat, Title: strings.Repeat("é", maxTitleRunes)})); err != nil {
		t.Errorf("title at the limit: %v", err)
	}
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: "not-a-uuid", Title: "x"})); code(err) != connect.CodeNotFound {
		t.Errorf("malformed id: %v", err)
	}
	if _, err := e.client.RenameChat(ctx, &harnessv1.RenameChatRequest{ChatId: chat, Title: "x"}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}

	// An unstarted chat can be renamed too, and the first message keeps the chosen title.
	fresh := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: fresh, Title: "Pinned"})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.send(alice, fresh, "hello there"); err != nil {
		t.Fatal(err)
	}
	e.finished(fresh)
	if got := e.get(alice, fresh).Chat.Title; got != "Pinned" {
		t.Fatalf("the first message overwrote the manual title: %q", got)
	}
}

func TestArchiveAndUnarchiveChat(t *testing.T) {
	e := newEnv(t, &fakeModels{})
	alice := e.db.user(t, "alice")
	ctx := context.Background()
	keep := e.started(t, alice, "keep me around")
	hide := e.started(t, alice, "hide me for now")

	resp, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: hide}))
	if err != nil || !resp.Chat.Archived {
		t.Fatalf("archive: %v %v", resp, err)
	}
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{}); len(chats) != 1 || chats[0].Id != keep {
		t.Fatalf("active history after archive = %v", chats)
	}
	archived := listed(t, e, alice, &harnessv1.ListChatsRequest{Archived: true})
	if len(archived) != 1 || archived[0].Id != hide || !archived[0].Archived {
		t.Fatalf("archived history = %v", archived)
	}
	// The chat itself stays readable and streamable by direct link.
	if got := e.get(alice, hide); len(got.Messages) == 0 {
		t.Fatal("an archived chat must stay readable")
	}
	// Archiving again keeps the first archive time.
	var first time.Time
	if err := e.db.pool.QueryRow(ctx, "SELECT archived_at FROM threads WHERE id=$1", uuid.MustParse(hide)).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: hide})); err != nil {
		t.Fatal(err)
	}
	var again time.Time
	if err := e.db.pool.QueryRow(ctx, "SELECT archived_at FROM threads WHERE id=$1", uuid.MustParse(hide)).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if !first.Equal(again) {
		t.Fatalf("re-archiving moved the archive time: %v -> %v", first, again)
	}

	// Sending a message restores the chat to the active history.
	if _, err := e.send(alice, hide, "actually, one more thing"); err != nil {
		t.Fatal(err)
	}
	e.finished(hide)
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{}); len(chats) != 2 {
		t.Fatalf("sending to an archived chat must restore it: %v", chats)
	}
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{Archived: true}); len(chats) != 0 {
		t.Fatalf("archived history after a send = %v", chats)
	}

	// Archive it again, then unarchive explicitly.
	if _, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: hide})); err != nil {
		t.Fatal(err)
	}
	un, err := e.client.UnarchiveChat(as(ctx, alice, &harnessv1.UnarchiveChatRequest{ChatId: hide}))
	if err != nil || un.Chat.Archived {
		t.Fatalf("unarchive: %v %v", un, err)
	}
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{}); len(chats) != 2 {
		t.Fatalf("active history after unarchive = %v", chats)
	}
	// Unarchiving an active chat is a no-op.
	if _, err := e.client.UnarchiveChat(as(ctx, alice, &harnessv1.UnarchiveChatRequest{ChatId: keep})); err != nil {
		t.Fatal(err)
	}

	// The archived filter combines with the target filters.
	models := e.create(alice, modelOf("model-a"))
	if _, err := e.send(alice, models, "model question"); err != nil {
		t.Fatal(err)
	}
	e.finished(models)
	if _, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: models})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: hide})); err != nil {
		t.Fatal(err)
	}
	got := listed(t, e, alice, &harnessv1.ListChatsRequest{Archived: true, Filter: &harnessv1.ListChatsRequest_ModelChats{ModelChats: true}})
	if len(got) != 1 || got[0].Id != models {
		t.Fatalf("archived model chats = %v", got)
	}

	if _, err := e.client.ArchiveChat(as(ctx, alice, &harnessv1.ArchiveChatRequest{ChatId: uuid.NewString()})); code(err) != connect.CodeNotFound {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := e.client.ArchiveChat(ctx, &harnessv1.ArchiveChatRequest{ChatId: hide}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous archive: %v", err)
	}
	if _, err := e.client.UnarchiveChat(ctx, &harnessv1.UnarchiveChatRequest{ChatId: hide}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous unarchive: %v", err)
	}
}

func TestDeleteChatRemovesTheChatAndItsMessages(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	ctx := context.Background()
	chat := e.started(t, alice, "delete me")
	if e.messageCount(chat) == 0 {
		t.Fatal("expected messages before deleting")
	}

	if _, err := e.client.DeleteChat(as(ctx, alice, &harnessv1.DeleteChatRequest{ChatId: chat})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.client.GetChat(as(ctx, alice, &harnessv1.GetChatRequest{ChatId: chat})); code(err) != connect.CodeNotFound {
		t.Fatalf("deleted chat still readable: %v", err)
	}
	if e.messageCount(chat) != 0 {
		t.Fatal("messages survived the delete")
	}
	if chats := listed(t, e, alice, &harnessv1.ListChatsRequest{}); len(chats) != 0 {
		t.Fatalf("history after delete = %v", chats)
	}
	if _, err := e.client.DeleteChat(as(ctx, alice, &harnessv1.DeleteChatRequest{ChatId: chat})); code(err) != connect.CodeNotFound {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := e.client.DeleteChat(ctx, &harnessv1.DeleteChatRequest{ChatId: chat}); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous: %v", err)
	}
}

func TestDeleteChatRefusesWhileATurnRuns(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	ctx := context.Background()
	chat := e.create(alice, agentOf("cluster-doctor"))
	gate := make(chan struct{})
	e.stub.setGate(gate)
	if _, err := e.send(alice, chat, "long running question"); err != nil {
		t.Fatal(err)
	}

	if _, err := e.client.DeleteChat(as(ctx, alice, &harnessv1.DeleteChatRequest{ChatId: chat})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete with an open turn: %v", err)
	}
	close(gate)
	e.finished(chat)
	if _, err := e.client.DeleteChat(as(ctx, alice, &harnessv1.DeleteChatRequest{ChatId: chat})); err != nil {
		t.Fatalf("delete after the turn ended: %v", err)
	}
}

func TestRegenerateChatTitleUsesTheTitlesSeam(t *testing.T) {
	ctx := context.Background()

	// Without a generator (#54 not wired) the RPC answers Unimplemented and changes nothing.
	off := newEnv(t, nil)
	alice := off.db.user(t, "alice")
	chat := off.started(t, alice, "a question")
	if _, err := off.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: chat})); code(err) != connect.CodeUnimplemented {
		t.Fatalf("without a generator: %v", err)
	}

	titles := &fakeTitles{}
	e := newEnv(t, nil)
	e.titles = titles
	alice = e.db.user(t, "alice")
	fresh := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: fresh})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("unstarted chat: %v", err)
	}
	if owners, _ := titles.calls(); len(owners) != 0 {
		t.Fatal("a refused regeneration reached the generator")
	}

	started := e.started(t, alice, "a question worth titling")
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: started, Title: "Manual"})); err != nil {
		t.Fatal(err)
	}
	if !e.titleManual(t, started) {
		t.Fatal("rename did not mark the title manual")
	}
	if _, err := e.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: started})); err != nil {
		t.Fatal(err)
	}
	owners, threads := titles.calls()
	if len(threads) != 1 || threads[0] != uuid.MustParse(started) || owners[0] != alice {
		t.Fatalf("generator calls: owners %v threads %v", owners, threads)
	}
	if !e.titleManual(t, started) {
		t.Fatal("the RPC must leave the marker alone: the generator clears it atomically with its title write")
	}
	if got := e.get(alice, started).Chat.Title; got != "Manual" {
		t.Fatalf("the ack must not change the title itself (the generator writes it asynchronously): %q", got)
	}

	// A generator refusal surfaces as Unavailable and keeps the manual marker.
	if _, err := e.client.RenameChat(as(ctx, alice, &harnessv1.RenameChatRequest{ChatId: started, Title: "Manual again"})); err != nil {
		t.Fatal(err)
	}
	titles.err = connect.NewError(connect.CodeResourceExhausted, "budget reached")
	if _, err := e.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: started})); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("a connect refusal must pass through: %v", err)
	}
	titles.err = context.DeadlineExceeded
	if _, err := e.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: started})); code(err) != connect.CodeUnavailable {
		t.Fatalf("a plain failure: %v", err)
	}
	if !e.titleManual(t, started) {
		t.Fatal("a refused regeneration must keep the manual-title protection")
	}
	titles.err = nil

	if _, err := e.client.RegenerateChatTitle(as(ctx, alice, &harnessv1.RegenerateChatTitleRequest{ChatId: "not-a-uuid"})); code(err) != connect.CodeNotFound {
		t.Errorf("malformed id: %v", err)
	}
	if _, err := e.client.RegenerateChatTitle(ctx, &harnessv1.RegenerateChatTitleRequest{ChatId: started}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}
}
