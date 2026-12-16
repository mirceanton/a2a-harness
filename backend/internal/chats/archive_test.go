package chats

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"google.golang.org/protobuf/proto"
)

func TestUpdateChatRenamesAndArchives(t *testing.T) {
	e := newEnv(t, &fakeModels{})
	ctx := context.Background()
	alice, bob := e.db.user(t, "alice"), e.db.user(t, "bob")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "first message"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	bobs := e.create(bob, agentOf("cluster-doctor"))
	if _, err := e.send(bob, bobs, "bob's message"); err != nil {
		t.Fatal(err)
	}
	e.finished(bobs)

	update := func(user uuid.UUID, req *harnessv1.UpdateChatRequest) (*harnessv1.Chat, error) {
		resp, err := e.client.UpdateChat(as(ctx, user, req))
		if err != nil {
			return nil, err
		}
		return resp.Chat, nil
	}

	// Rename trims; the snapshot agrees.
	got, err := update(alice, &harnessv1.UpdateChatRequest{ChatId: chat, Title: proto.String("  Incident review  ")})
	if err != nil || got.Title != "Incident review" || got.Archived {
		t.Fatalf("rename = %+v %v", got, err)
	}
	if snap := e.get(alice, chat); snap.Chat.Title != "Incident review" {
		t.Fatalf("snapshot title = %q", snap.Chat.Title)
	}
	for name, req := range map[string]*harnessv1.UpdateChatRequest{
		"empty title":  {ChatId: chat, Title: proto.String("   ")},
		"long title":   {ChatId: chat, Title: proto.String(strings.Repeat("x", maxTitleLength+1))},
		"nothing set":  {ChatId: chat},
		"someone else": {ChatId: bobs},
		"malformed id": {ChatId: "not-a-uuid"},
		"unknown id":   {ChatId: uuid.NewString()},
	} {
		if _, err := update(alice, req); code(err) != connect.CodeInvalidArgument && code(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := update(alice, &harnessv1.UpdateChatRequest{ChatId: chat, Title: proto.String(strings.Repeat("x", maxTitleLength))}); err != nil {
		t.Errorf("max-length title: %v", err)
	}
	if _, err := update(bob, &harnessv1.UpdateChatRequest{ChatId: chat, Title: proto.String("mine")}); code(err) != connect.CodeNotFound {
		t.Errorf("bob renamed alice's chat: %v", err)
	}

	// Archive hides the chat from the default list, keeps it readable, and refuses messages.
	got, err = update(alice, &harnessv1.UpdateChatRequest{ChatId: chat, Archived: proto.Bool(true)})
	if err != nil || !got.Archived {
		t.Fatalf("archive = %+v %v", got, err)
	}
	list := func(filter harnessv1.ArchiveFilter) []string {
		resp, err := e.client.ListChats(as(ctx, alice, &harnessv1.ListChatsRequest{ArchiveFilter: filter}))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, g := range resp.Groups {
			for _, c := range g.Chats {
				out = append(out, c.Id)
			}
		}
		return out
	}
	if ids := list(harnessv1.ArchiveFilter_ARCHIVE_FILTER_UNSPECIFIED); len(ids) != 0 {
		t.Fatalf("default list still shows the archived chat: %v", ids)
	}
	if ids := list(harnessv1.ArchiveFilter_ARCHIVE_FILTER_ACTIVE); len(ids) != 0 {
		t.Fatalf("active list shows the archived chat: %v", ids)
	}
	if ids := list(harnessv1.ArchiveFilter_ARCHIVE_FILTER_ARCHIVED); len(ids) != 1 || ids[0] != chat {
		t.Fatalf("archived list = %v", ids)
	}
	if ids := list(harnessv1.ArchiveFilter_ARCHIVE_FILTER_ALL); len(ids) != 1 || ids[0] != chat {
		t.Fatalf("all list = %v", ids)
	}
	if snap := e.get(alice, chat); !snap.Chat.Archived || len(snap.Messages) == 0 {
		t.Fatalf("archived snapshot = %+v", snap.Chat)
	}
	if _, err := e.send(alice, chat, "still there?"); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("send to archived chat: %v", err)
	}

	// Restore brings it back and accepts messages again.
	got, err = update(alice, &harnessv1.UpdateChatRequest{ChatId: chat, Archived: proto.Bool(false)})
	if err != nil || got.Archived {
		t.Fatalf("restore = %+v %v", got, err)
	}
	if ids := list(harnessv1.ArchiveFilter_ARCHIVE_FILTER_UNSPECIFIED); len(ids) != 1 || ids[0] != chat {
		t.Fatalf("restored chat missing from the default list: %v", ids)
	}
	if _, err := e.send(alice, chat, "back again"); err != nil {
		t.Fatalf("send after restore: %v", err)
	}
	e.finished(chat)
}

func TestDeleteChatRemovesOnlyOwnedChats(t *testing.T) {
	e := newEnv(t, &fakeModels{})
	ctx := context.Background()
	alice, bob := e.db.user(t, "alice"), e.db.user(t, "bob")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "to be deleted"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)

	del := func(user uuid.UUID, id string) error {
		_, err := e.client.DeleteChat(as(ctx, user, &harnessv1.DeleteChatRequest{ChatId: id}))
		return err
	}
	if err := del(bob, chat); code(err) != connect.CodeNotFound {
		t.Fatalf("bob deleted alice's chat: %v", err)
	}
	if err := del(alice, "not-a-uuid"); code(err) != connect.CodeNotFound {
		t.Fatalf("malformed id: %v", err)
	}
	if err := del(alice, chat); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := del(alice, chat); code(err) != connect.CodeNotFound {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := e.client.GetChat(as(ctx, alice, &harnessv1.GetChatRequest{ChatId: chat})); code(err) != connect.CodeNotFound {
		t.Fatalf("deleted chat still readable: %v", err)
	}
	var n int
	if err := e.db.pool.QueryRow(ctx, "SELECT count(*) FROM messages WHERE thread_id=$1", uuid.MustParse(chat)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("messages left behind: %d %v", n, err)
	}
	resp, err := e.client.ListChats(as(ctx, alice, &harnessv1.ListChatsRequest{ArchiveFilter: harnessv1.ArchiveFilter_ARCHIVE_FILTER_ALL}))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range resp.Groups {
		if len(g.Chats) != 0 {
			t.Fatalf("deleted chat still listed: %+v", g.Chats)
		}
	}
}
