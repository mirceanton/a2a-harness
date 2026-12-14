package chats

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestCreateChatValidatesTargets(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	ctx := context.Background()

	resp, err := e.client.CreateChat(as(ctx, alice, &harnessv1.CreateChatRequest{}))
	if err != nil || resp.Chat.Target != nil || resp.Chat.TargetLocked || resp.Chat.Origin != harnessv1.Origin_ORIGIN_CHAT {
		t.Fatalf("no target: %v %v", resp, err)
	}
	resp, err = e.client.CreateChat(as(ctx, alice, &harnessv1.CreateChatRequest{Target: agentOf("coordinator")}))
	if err != nil || resp.Chat.Target.GetAgent().GetName() != "coordinator" || resp.Chat.Target.GetAgent().GetKind() != harnessv1.AgentKind_AGENT_KIND_TEAM {
		t.Fatalf("agent target keeps the catalog's kind: %v %v", resp, err)
	}
	resp, err = e.client.CreateChat(as(ctx, alice, &harnessv1.CreateChatRequest{Target: modelOf("deepseek-v4.1-flash", "utils")}))
	if err != nil || resp.Chat.Target.GetModel().GetModelId() != "deepseek-v4.1-flash" || resp.Chat.Target.GetModel().GetMcpServerIds()[0] != "utils" {
		t.Fatalf("model target: %v %v", resp, err)
	}
	for name, target := range map[string]*harnessv1.Target{"unknown or hidden agent": agentOf("generic-chat"), "model without id": modelOf("")} {
		if _, err = e.client.CreateChat(as(ctx, alice, &harnessv1.CreateChatRequest{Target: target})); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err = e.client.CreateChat(as(ctx, alice, &harnessv1.CreateChatRequest{Target: agentOf("starting")})); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("agent that is not ready: %v", err)
	}
	if _, err = e.client.CreateChat(ctx, &harnessv1.CreateChatRequest{}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("anonymous: %v", err)
	}
}

func TestLeadingMentionSetsTheTargetAndIsStripped(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")

	chat := e.create(alice, nil)
	if _, err := e.send(alice, chat, "choose first"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("no target and no mention: %v", err)
	}
	if e.messageCount(chat) != 0 {
		t.Fatal("a refused send must not store the message")
	}
	if _, err := e.send(alice, chat, "@nobody hi"); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown agent: %v", err)
	}
	if _, err := e.send(alice, chat, "@starting hi"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("agent that is not ready: %v", err)
	}
	if _, err := e.send(alice, chat, "@cluster-doctor"); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("a mention alone is not a message: %v", err)
	}

	msg, err := e.send(alice, chat, "@cluster-doctor   check the nodes please")
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Parts[0].GetText(); got != "check the nodes please" || msg.Author != harnessv1.MessageAuthor_MESSAGE_AUTHOR_USER {
		t.Fatalf("stored message = %+v", msg)
	}
	e.finished(chat)
	if sent := e.stub.sent(); len(sent) != 1 || sent[0] != "check the nodes please" {
		t.Fatalf("the agent must not see the mention: %q", sent)
	}
	got := e.get(alice, chat).Chat
	if got.Target.GetAgent().GetName() != "cluster-doctor" || !got.TargetLocked || got.Title != "check the nodes please" {
		t.Fatalf("chat = %+v", got)
	}

	// The mention only counts in the first message of a new chat: later it is ordinary text.
	if _, err = e.send(alice, chat, "@repo-engineer take over"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	if sent := e.stub.sent(); sent[1] != "@repo-engineer take over" {
		t.Fatalf("second message = %q", sent[1])
	}
	if e.get(alice, chat).Chat.Target.GetAgent().GetName() != "cluster-doctor" {
		t.Fatal("a later mention changed the target")
	}

	// '@' in the middle of a first message is plain text for the chosen target.
	preset := e.create(alice, agentOf("repo-engineer"))
	if _, err = e.send(alice, preset, "ask @cluster-doctor about it"); err != nil {
		t.Fatal(err)
	}
	e.finished(preset)
	if e.get(alice, preset).Chat.Target.GetAgent().GetName() != "repo-engineer" {
		t.Fatal("a mid-text mention changed the target")
	}
	// A mention in the first message overrides the target chosen at creation.
	if _, err = e.send(alice, e.create(alice, agentOf("repo-engineer")), "@coordinator plan this"); err != nil {
		t.Fatal(err)
	}
}

func TestTargetsLockAfterTheFirstMessage(t *testing.T) {
	models := &fakeModels{}
	e := newEnv(t, models)
	alice := e.db.user(t, "alice")
	ctx := context.Background()
	send := func(chat string, target *harnessv1.Target, msg string) error {
		_, err := e.client.SendMessage(as(ctx, alice, &harnessv1.SendMessageRequest{ChatId: chat, Parts: text(msg), Target: target}))
		return err
	}

	agentChat := e.create(alice, agentOf("cluster-doctor"))
	if err := send(agentChat, agentOf("cluster-doctor"), "one"); err != nil {
		t.Fatal(err)
	}
	e.finished(agentChat)
	if err := send(agentChat, agentOf("repo-engineer"), "two"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("other agent: %v", err)
	}
	if err := send(agentChat, modelOf("m"), "two"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("model on an agent chat: %v", err)
	}
	if err := send(agentChat, agentOf("cluster-doctor"), "two"); err != nil {
		t.Fatalf("restating the same agent is fine: %v", err)
	}
	e.finished(agentChat)

	// Model chats may change model and servers between turns, never kind.
	modelChat := e.create(alice, modelOf("model-a", "utils"))
	if err := send(modelChat, nil, "hello"); err != nil {
		t.Fatal(err)
	}
	if err := send(modelChat, modelOf("model-b", "flux", "grafana"), "again"); err != nil {
		t.Fatal(err)
	}
	if err := send(modelChat, agentOf("cluster-doctor"), "x"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("agent on a model chat: %v", err)
	}
	got := e.get(alice, modelChat).Chat.Target.GetModel()
	if got.GetModelId() != "model-b" || strings.Join(got.GetMcpServerIds(), ",") != "flux,grafana" {
		t.Fatalf("model target = %v", got)
	}
	if len(models.turns) != 2 || models.turns[0].Model != "model-a" || models.turns[1].Model != "model-b" || models.turns[1].Token != "user-token" || models.turns[0].Text != "hello" {
		t.Fatalf("model turns = %+v", models.turns)
	}
}

func TestModelChatsAreUnimplementedUntilTheGenericAgentExists(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, modelOf("model-a"))
	if _, err := e.send(alice, chat, "hello"); code(err) != connect.CodeUnimplemented || !strings.Contains(err.Error(), "model chats") {
		t.Fatalf("err = %v", err)
	}
	if e.messageCount(chat) != 0 || e.get(alice, chat).Chat.TargetLocked {
		t.Fatal("an unimplemented send must leave the chat untouched")
	}
}

func TestEveryRPCHidesOtherUsersChats(t *testing.T) {
	e := newEnv(t, nil)
	alice, mallory := e.db.user(t, "alice"), e.db.user(t, "mallory")
	e.admins[mallory] = false
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "private"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	ctx := context.Background()

	checks := map[string]error{}
	_, checks["GetChat"] = e.client.GetChat(as(ctx, mallory, &harnessv1.GetChatRequest{ChatId: chat}))
	_, checks["SendMessage"] = e.client.SendMessage(as(ctx, mallory, &harnessv1.SendMessageRequest{ChatId: chat, Parts: text("hi")}))
	_, checks["CancelTurn"] = e.client.CancelTurn(as(ctx, mallory, &harnessv1.CancelTurnRequest{ChatId: chat}))
	_, checks["RenameChat"] = e.client.RenameChat(as(ctx, mallory, &harnessv1.RenameChatRequest{ChatId: chat, Title: "stolen"}))
	_, checks["ArchiveChat"] = e.client.ArchiveChat(as(ctx, mallory, &harnessv1.ArchiveChatRequest{ChatId: chat}))
	_, checks["UnarchiveChat"] = e.client.UnarchiveChat(as(ctx, mallory, &harnessv1.UnarchiveChatRequest{ChatId: chat}))
	_, checks["DeleteChat"] = e.client.DeleteChat(as(ctx, mallory, &harnessv1.DeleteChatRequest{ChatId: chat}))
	_, checks["RegenerateChatTitle"] = e.client.RegenerateChatTitle(as(ctx, mallory, &harnessv1.RegenerateChatTitleRequest{ChatId: chat}))
	stream, err := e.client.StreamChat(as(ctx, mallory, &harnessv1.StreamChatRequest{ChatId: chat}))
	if err != nil {
		t.Fatal(err)
	}
	_, checks["StreamChat"] = stream.Receive()
	_, checks["malformed id"] = e.client.GetChat(as(ctx, mallory, &harnessv1.GetChatRequest{ChatId: "not-a-uuid"}))
	_, checks["unknown id"] = e.client.GetChat(as(ctx, mallory, &harnessv1.GetChatRequest{ChatId: uuid.NewString()}))
	for name, err := range checks {
		if code(err) != connect.CodeNotFound {
			t.Errorf("%s: %v, want NotFound for ids that are not yours", name, err)
		}
	}
	list, err := e.client.ListChats(as(ctx, mallory, &harnessv1.ListChatsRequest{}))
	if err != nil || len(list.Groups) != 0 {
		t.Fatalf("mallory's list: %v %v", list, err)
	}
	if got := e.get(alice, chat); len(got.Messages) == 0 {
		t.Fatal("alice lost her chat")
	}
}

func TestSendIsIdempotentByRequestID(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	ctx := context.Background()
	send := func(requestID string) *harnessv1.Message {
		resp, err := e.client.SendMessage(as(ctx, alice, &harnessv1.SendMessageRequest{ChatId: chat, Parts: text("once"), RequestId: requestID}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Message
	}
	first := send("req-1")
	again := send("req-1") // while the first turn may still be running
	if first.Id != again.Id || first.Parts[0].GetText() != "once" {
		t.Fatalf("repeat returned %v, original %v", again, first)
	}
	e.finished(chat)
	if again = send("req-1"); again.Id != first.Id {
		t.Fatal("a repeat after the turn ended must still return the original")
	}
	if sent := e.stub.sent(); len(sent) != 1 || e.messageCount(chat) != 2 { // user message + the agent's reply
		t.Fatalf("sent %q, messages %d", sent, e.messageCount(chat))
	}
	if _, err := e.client.SendMessage(as(ctx, alice, &harnessv1.SendMessageRequest{ChatId: chat, Parts: text("x"), RequestId: strings.Repeat("r", 200)})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("oversized request id: %v", err)
	}
	// The same request id in another chat is a different request.
	other := e.create(alice, agentOf("cluster-doctor"))
	resp, err := e.client.SendMessage(as(ctx, alice, &harnessv1.SendMessageRequest{ChatId: other, Parts: text("once"), RequestId: "req-1"}))
	if err != nil || resp.Message.Id == first.Id {
		t.Fatalf("other chat: %v %v", resp, err)
	}
}

func TestOnlyTextPartsAreAccepted(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	file := []*harnessv1.Part{{Content: &harnessv1.Part_File{File: &harnessv1.Attachment{Id: "att"}}}}
	if _, err := e.client.SendMessage(as(context.Background(), alice, &harnessv1.SendMessageRequest{ChatId: chat, Parts: file})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("attachment: %v", err)
	}
	for _, empty := range []string{"", "   \n"} {
		if _, err := e.send(alice, chat, empty); code(err) != connect.CodeInvalidArgument {
			t.Fatalf("empty %q: %v", empty, err)
		}
	}
}

func TestOneTurnAtATime(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	gate := make(chan struct{})
	e.stub.setGate(gate)

	if _, err := e.send(alice, chat, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.send(alice, chat, "second"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second send while running: %v", err)
	}
	if e.messageCount(chat) != 1 || len(e.stub.sent()) != 1 {
		t.Fatalf("the refused message leaked: %d messages, sent %q", e.messageCount(chat), e.stub.sent())
	}
	close(gate)
	e.finished(chat)
	e.stub.setGate(nil)
	if _, err := e.send(alice, chat, "third"); err != nil {
		t.Fatalf("after the turn ended: %v", err)
	}
	e.finished(chat)
	if sent := e.stub.sent(); strings.Join(sent, ",") != "first,third" {
		t.Fatalf("sent = %q", sent)
	}
	// The A2A context is the chat's: the second turn continued it.
	if e.stub.contexts[1] == "" || e.stub.contexts[1] != "ctx-1" {
		t.Fatalf("contexts = %q", e.stub.contexts)
	}
}

func TestRefusedSendsAreRolledBack(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	e.stub.mu.Lock()
	e.stub.reject = 429
	e.stub.mu.Unlock()

	if _, err := e.send(alice, chat, "hello"); code(err) != connect.CodeResourceExhausted {
		t.Fatalf("budget: %v", err)
	}
	got := e.get(alice, chat)
	if len(got.Messages) != 0 || got.Chat.TargetLocked || got.Chat.Title != "" {
		t.Fatalf("a refused first send must leave no trace: %+v", got)
	}
	var budget bool
	for _, ev := range got.Events {
		budget = budget || ev.GetError().GetCode() == harnessv1.ChatErrorCode_CHAT_ERROR_CODE_BUDGET_REACHED
	}
	if !budget {
		t.Fatalf("the refusal should be in the event log: %v", got.Events)
	}
	e.stub.mu.Lock()
	e.stub.reject = 0
	e.stub.mu.Unlock()
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestCancelTurn(t *testing.T) {
	e := newEnv(t, nil)
	alice, admin, other := e.db.user(t, "alice"), e.db.user(t, "admin"), e.db.user(t, "other")
	e.admins[admin] = true
	chat := e.create(alice, agentOf("cluster-doctor"))
	ctx := context.Background()
	cancel := func(user uuid.UUID) error {
		_, err := e.client.CancelTurn(as(ctx, user, &harnessv1.CancelTurnRequest{ChatId: chat}))
		return err
	}
	if err := cancel(alice); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("nothing running: %v", err)
	}
	e.stub.setGate(make(chan struct{}))
	if _, err := e.send(alice, chat, "slow"); err != nil {
		t.Fatal(err)
	}
	if err := cancel(other); code(err) != connect.CodeNotFound {
		t.Fatalf("stranger: %v", err)
	}
	if err := cancel(admin); err != nil { // administrators may cancel, never read
		t.Fatalf("admin: %v", err)
	}
	e.finished(chat)
	if len(e.stub.cancelled) != 1 {
		t.Fatalf("cancelled = %v", e.stub.cancelled)
	}
	if _, err := e.client.GetChat(as(ctx, admin, &harnessv1.GetChatRequest{ChatId: chat})); code(err) != connect.CodeNotFound {
		t.Fatalf("admin reading someone's chat: %v", err)
	}
	states := ""
	for _, ev := range e.get(alice, chat).Events {
		if c := ev.GetTaskStateChange(); c != nil {
			states += strings.TrimPrefix(c.State.String(), "TASK_STATE_") + " "
		}
	}
	if !strings.Contains(states, "CANCELED") {
		t.Fatalf("states = %q", states)
	}
}

func TestGetChatReturnsAConsistentSnapshot(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "hello there"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	got := e.get(alice, chat)
	if len(got.Messages) != 2 || got.Messages[0].Author != harnessv1.MessageAuthor_MESSAGE_AUTHOR_USER ||
		got.Messages[1].Author != harnessv1.MessageAuthor_MESSAGE_AUTHOR_AGENT || got.Messages[1].Parts[0].GetText() != "ok" || got.Messages[1].AgentName != "cluster-doctor" {
		t.Fatalf("messages = %v", got.Messages)
	}
	if len(got.Events) == 0 || got.LastEventId != got.Events[len(got.Events)-1].Id {
		t.Fatalf("cursor %q does not match the last event of %d", got.LastEventId, len(got.Events))
	}
	for i := 1; i < len(got.Events); i++ {
		if a, b := mustInt(got.Events[i-1].Id), mustInt(got.Events[i].Id); a >= b {
			t.Fatalf("events out of order: %d then %d", a, b)
		}
	}
	empty := e.get(alice, e.create(alice, nil))
	if empty.LastEventId != "" || len(empty.Events) != 0 {
		t.Fatalf("empty chat: %+v", empty)
	}
}

func mustInt(s string) int64 {
	var n int64
	if _, err := fmt.Sscan(s, &n); err != nil {
		panic(err)
	}
	return n
}

func TestTitleCutsOnAWordBoundary(t *testing.T) {
	for in, want := range map[string]string{
		"short message":         "short message",
		"  spaced \n out  ":     "spaced out",
		strings.Repeat("a", 61): strings.Repeat("a", 60) + "…",
		"the quick brown fox jumps over the lazy dog and keeps on running far": "the quick brown fox jumps over the lazy dog and keeps on…",
		"exactly sixty characters long, no more and no less than this ok":      "exactly sixty characters long, no more and no less than this…",
	} {
		if got := title(in); got != want {
			t.Errorf("title(%q) = %q, want %q", in, got, want)
		}
	}
	if got := title(strings.Repeat("é", 70)); len([]rune(got)) != 61 {
		t.Errorf("multibyte title has %d runes", len([]rune(got)))
	}
}

func TestMentionParsing(t *testing.T) {
	for _, tc := range []struct {
		in, agent, rest string
		ok              bool
	}{
		{"@cluster-doctor hi", "cluster-doctor", "hi", true},
		{"@a.b_c-1   spaced   out ", "a.b_c-1", "spaced   out", true},
		{"@solo", "solo", "", true},
		{"hello @cluster-doctor", "", "hello @cluster-doctor", false},
		{" @cluster-doctor hi", "", " @cluster-doctor hi", false},
		{"@ nobody", "", "@ nobody", false},
		{"@@x hi", "", "@@x hi", false},
		{"mail me@example.com", "", "mail me@example.com", false},
	} {
		agent, rest, ok := parseMention(tc.in)
		if agent != tc.agent || rest != tc.rest || ok != tc.ok {
			t.Errorf("parseMention(%q) = %q %q %v", tc.in, agent, rest, ok)
		}
	}
}

func TestGroupingFollowsTheCallersCalendar(t *testing.T) {
	// "now" is 23:30 UTC on Friday 11 Dec; in Auckland (UTC+13) it is already Saturday 12 Dec.
	now := time.Date(2026, 12, 11, 23, 30, 0, 0, time.UTC)
	auckland, _ := time.LoadLocation("Pacific/Auckland")
	la, _ := time.LoadLocation("America/Los_Angeles")
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name string
		when string
		loc  *time.Location
		want harnessv1.ChatGroup
	}{
		{"same UTC day", "2026-12-11T00:00:01Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_TODAY},
		{"just past UTC midnight is yesterday", "2026-12-10T23:59:59Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_YESTERDAY},
		{"UTC yesterday is today in Auckland", "2026-12-11T12:00:00Z", auckland, harnessv1.ChatGroup_CHAT_GROUP_TODAY},
		{"UTC today is yesterday in Auckland", "2026-12-11T05:00:00Z", auckland, harnessv1.ChatGroup_CHAT_GROUP_YESTERDAY},
		{"Los Angeles is still on Friday", "2026-12-11T20:00:00Z", la, harnessv1.ChatGroup_CHAT_GROUP_TODAY},
		{"two days back", "2026-12-09T10:00:00Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_THIS_WEEK},
		{"six days back", "2026-12-05T23:59:00Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_THIS_WEEK},
		{"seven days back", "2026-12-04T23:59:00Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_EARLIER},
		{"last year", "2025-12-11T12:00:00Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_EARLIER},
		{"clock skew into the future", "2026-12-12T03:00:00Z", time.UTC, harnessv1.ChatGroup_CHAT_GROUP_TODAY},
	} {
		if got := chatGroup(now, at(tc.when), tc.loc); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestListChatsGroupsFiltersAndPages(t *testing.T) {
	e := newEnv(t, &fakeModels{})
	e.now = time.Date(2026, 12, 11, 23, 30, 0, 0, time.UTC)
	alice, bob := e.db.user(t, "alice"), e.db.user(t, "bob")
	ctx := context.Background()

	start := func(user uuid.UUID, target *harnessv1.Target, msg string, at time.Time) string {
		chat := e.create(user, target)
		if _, err := e.send(user, chat, msg); err != nil {
			t.Fatal(err)
		}
		e.finished(chat)
		e.setActivity(chat, at)
		return chat
	}
	day := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	a1 := start(alice, agentOf("cluster-doctor"), "agent today", day(11, 22))
	m1 := start(alice, modelOf("model-a"), "model yesterday UTC", day(10, 10))
	a2 := start(alice, agentOf("repo-engineer"), "agent this week", day(8, 9))
	a3 := start(alice, agentOf("cluster-doctor"), "agent earlier", day(1, 9))
	start(bob, agentOf("cluster-doctor"), "bob's", day(11, 22))
	draft := e.create(alice, agentOf("cluster-doctor")) // never started: hidden
	list := func(req *harnessv1.ListChatsRequest) *harnessv1.ListChatsResponse {
		resp, err := e.client.ListChats(as(ctx, alice, req))
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	flat := func(r *harnessv1.ListChatsResponse) (out []string) {
		for _, g := range r.Groups {
			for _, c := range g.Chats {
				out = append(out, g.Group.String()[len("CHAT_GROUP_"):]+":"+c.Id)
			}
		}
		return out
	}

	utc := flat(list(&harnessv1.ListChatsRequest{}))
	want := []string{"TODAY:" + a1, "YESTERDAY:" + m1, "THIS_WEEK:" + a2, "EARLIER:" + a3}
	if strings.Join(utc, " ") != strings.Join(want, " ") {
		t.Fatalf("UTC grouping\n got %v\nwant %v (draft %s must be hidden)", utc, want, draft)
	}
	// In Auckland it is already Saturday: the chat from "yesterday" UTC is two days back there.
	nz := flat(list(&harnessv1.ListChatsRequest{TimeZone: "Pacific/Auckland"}))
	if nz[0] != "TODAY:"+a1 || nz[1] != "THIS_WEEK:"+m1 {
		t.Fatalf("Auckland grouping: %v", nz)
	}
	if _, err := e.client.ListChats(as(ctx, alice, &harnessv1.ListChatsRequest{TimeZone: "Mars/Olympus"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad zone: %v", err)
	}

	models := flat(list(&harnessv1.ListChatsRequest{Filter: &harnessv1.ListChatsRequest_ModelChats{ModelChats: true}}))
	if len(models) != 1 || !strings.HasSuffix(models[0], m1) {
		t.Fatalf("model filter: %v", models)
	}
	doctor := flat(list(&harnessv1.ListChatsRequest{Filter: &harnessv1.ListChatsRequest_AgentName{AgentName: "cluster-doctor"}}))
	if len(doctor) != 2 || !strings.HasSuffix(doctor[0], a1) || !strings.HasSuffix(doctor[1], a3) {
		t.Fatalf("agent filter: %v", doctor)
	}

	// Keyset paging: no gaps, no repeats, also across chats with identical activity times.
	e.setActivity(a2, day(10, 10))
	var paged []string
	token := ""
	for pages := 0; ; pages++ {
		resp := list(&harnessv1.ListChatsRequest{PageSize: 1, PageToken: token})
		for _, g := range resp.Groups {
			for _, c := range g.Chats {
				paged = append(paged, c.Id)
			}
		}
		if token = resp.NextPageToken; token == "" {
			if pages != 3 {
				t.Fatalf("pages = %d", pages+1)
			}
			break
		}
	}
	seen := map[string]bool{}
	for _, id := range paged {
		if seen[id] {
			t.Fatalf("repeated %s in %v", id, paged)
		}
		seen[id] = true
	}
	if len(paged) != 4 || paged[0] != a1 || paged[3] != a3 {
		t.Fatalf("paged = %v", paged)
	}
	if _, err := e.client.ListChats(as(ctx, alice, &harnessv1.ListChatsRequest{PageToken: "garbage"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad token: %v", err)
	}
}

func TestWaitingForApprovalComesFromPendingApprovals(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "needs approval"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	ctx := context.Background()
	waiting := func() bool {
		resp, err := e.client.ListChats(as(ctx, alice, &harnessv1.ListChatsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return resp.Groups[0].Chats[0].WaitingForApproval && e.get(alice, chat).Chat.WaitingForApproval
	}
	if waiting() {
		t.Fatal("no approval yet")
	}
	// T18 creates approvals; here a row stands in for one.
	_, err := e.db.pool.Exec(ctx, `INSERT INTO approvals (task_id,owner_id,requesting_agent,expires_at)
		SELECT id,owner_id,'cluster-doctor',now()+interval '1 day' FROM tasks WHERE thread_id=$1`, uuid.MustParse(chat))
	if err != nil {
		t.Fatal(err)
	}
	if !waiting() {
		t.Fatal("a pending approval should light the chat")
	}
	if _, err = e.db.pool.Exec(ctx, "UPDATE approvals SET state='APPROVED'"); err != nil {
		t.Fatal(err)
	}
	if waiting() {
		t.Fatal("a decided approval should not")
	}
}
