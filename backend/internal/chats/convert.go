package chats

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func fromPG(id pgtype.UUID) uuid.UUID { return uuid.UUID(id.Bytes) }

// chatRow is what both chat queries return beyond the thread itself.
type chatRow struct {
	thread       db.Thread
	waiting      bool
	automationID string
}

func rowOfList(r db.ListOwnedChatsRow) chatRow {
	return chatRow{thread: db.Thread{ID: r.ID, OwnerID: r.OwnerID, TargetKind: r.TargetKind, AgentName: r.AgentName, Target: r.Target,
		ModelID: r.ModelID, McpServerIds: r.McpServerIds, Title: r.Title, Origin: r.Origin, TargetLocked: r.TargetLocked,
		LastActivity: r.LastActivity, CreatedAt: r.CreatedAt, Archived: r.Archived}, waiting: r.WaitingForApproval, automationID: r.AutomationID}
}

func rowOfGet(r db.GetOwnedChatRow) chatRow {
	return chatRow{thread: db.Thread{ID: r.ID, OwnerID: r.OwnerID, TargetKind: r.TargetKind, AgentName: r.AgentName, Target: r.Target,
		ModelID: r.ModelID, McpServerIds: r.McpServerIds, Title: r.Title, Origin: r.Origin, TargetLocked: r.TargetLocked,
		LastActivity: r.LastActivity, CreatedAt: r.CreatedAt, Archived: r.Archived}, waiting: r.WaitingForApproval, automationID: r.AutomationID}
}

func rowOfUpdate(r db.UpdateOwnedChatRow) chatRow {
	return chatRow{thread: db.Thread{ID: r.ID, OwnerID: r.OwnerID, TargetKind: r.TargetKind, AgentName: r.AgentName, Target: r.Target,
		ModelID: r.ModelID, McpServerIds: r.McpServerIds, Title: r.Title, Origin: r.Origin, TargetLocked: r.TargetLocked,
		LastActivity: r.LastActivity, CreatedAt: r.CreatedAt, Archived: r.Archived}, waiting: r.WaitingForApproval, automationID: r.AutomationID}
}

// protoChat is the API summary of a chat. The A2A context stays private to the backend.
func protoChat(r chatRow) *harnessv1.Chat {
	origin := harnessv1.Origin_ORIGIN_CHAT
	if r.thread.Origin == "AUTOMATION_RUN" {
		origin = harnessv1.Origin_ORIGIN_AUTOMATION_RUN
	}
	return &harnessv1.Chat{
		Id: fromPG(r.thread.ID).String(), Title: r.thread.Title, Target: threadTarget(r.thread), TargetLocked: r.thread.TargetLocked,
		WaitingForApproval: r.waiting, UpdatedAt: timestamppb.New(r.thread.LastActivity.Time), Origin: origin, AutomationId: r.automationID,
		Archived: r.thread.Archived,
	}
}

var authors = map[string]harnessv1.MessageAuthor{
	"USER": harnessv1.MessageAuthor_MESSAGE_AUTHOR_USER, "AGENT": harnessv1.MessageAuthor_MESSAGE_AUTHOR_AGENT, "MODEL": harnessv1.MessageAuthor_MESSAGE_AUTHOR_MODEL,
}

// protoMessage decodes a stored message; content_parts is a JSON array of protojson Parts.
func protoMessage(m db.Message) (*harnessv1.Message, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(m.ContentParts, &raws); err != nil {
		return nil, fmt.Errorf("message %s parts: %w", fromPG(m.ID), err)
	}
	msg := &harnessv1.Message{Id: fromPG(m.ID).String(), Author: authors[m.Author], TaskId: m.A2aTaskID.String,
		CreatedAt: timestamppb.New(m.CreatedAt.Time), AgentName: m.AgentName.String}
	for _, raw := range raws {
		var p harnessv1.Part
		if err := protojson.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("message %s part: %w", fromPG(m.ID), err)
		}
		msg.Parts = append(msg.Parts, &p)
	}
	return msg, nil
}

func protoEvent(e db.ChatEvent) (*harnessv1.ChatEvent, error) {
	ev := &harnessv1.ChatEvent{}
	if err := protojson.Unmarshal(e.Payload, ev); err != nil {
		return nil, fmt.Errorf("event %d: %w", e.ID, err)
	}
	ev.Id = fmt.Sprint(e.ID)
	return ev, nil
}

// partsJSON serialises the message parts including text and attachment references.
func partsJSON(text string, attachments []db.Attachment) []byte {
	var raws []json.RawMessage
	if text != "" {
		raws = append(raws, mustJSON(&harnessv1.Part{Content: &harnessv1.Part_Text{Text: text}}))
	}
	for _, info := range attachments {
		id := fromPG(info.ID).String()
		p := &harnessv1.Part{Content: &harnessv1.Part_File{File: &harnessv1.Attachment{
			Id: id, Name: info.Name, ContentType: info.ContentType,
			SizeBytes: info.SizeBytes, Expired: info.Expired,
			DownloadUrl: "/api/attachments/" + id,
		}}}
		raws = append(raws, mustJSON(p))
	}
	b, _ := json.Marshal(raws)
	return b
}

func mustJSON(p *harnessv1.Part) json.RawMessage {
	b, err := protojson.Marshal(p)
	if err != nil {
		panic(err) // a text part always marshals
	}
	return b
}

// chatGroup puts a chat into its date bucket for the caller's calendar: today, yesterday, the rest of the
// last week (2 to 6 days back), or earlier.
func chatGroup(now, at time.Time, loc *time.Location) harnessv1.ChatGroup {
	civil := func(t time.Time) time.Time {
		y, m, d := t.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	days := int(civil(now).Sub(civil(at)).Hours() / 24)
	switch {
	case days <= 0:
		return harnessv1.ChatGroup_CHAT_GROUP_TODAY
	case days == 1:
		return harnessv1.ChatGroup_CHAT_GROUP_YESTERDAY
	case days < 7:
		return harnessv1.ChatGroup_CHAT_GROUP_THIS_WEEK
	}
	return harnessv1.ChatGroup_CHAT_GROUP_EARLIER
}
