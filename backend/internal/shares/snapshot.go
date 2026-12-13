package shares

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

type draft struct {
	message *harnessv1.Message
	chunks  []string
}

func projectSnapshot(source *harnessv1.GetChatResponse, decisions []*harnessv1.Approval, opts *harnessv1.ShareOptions) *harnessv1.GetSharedViewResponse {
	chat := source.GetChat()
	chat.WaitingForApproval = opts.GetIncludePendingApprovals() && chat.GetWaitingForApproval()
	if model := chat.GetTarget().GetModel(); model != nil && !opts.GetIncludeToolDetails() {
		model.McpServerIds = nil
	}
	view := &harnessv1.GetSharedViewResponse{Chat: chat}
	for _, msg := range source.GetMessages() {
		msg.Parts = filterParts(msg.GetParts(), opts.GetIncludeAttachments())
		if len(msg.Parts) > 0 {
			view.Messages = append(view.Messages, msg)
		}
	}

	// Completed messages come from the messages table. Fold unfinished
	// streams once so the snapshot contains neither deltas nor replaced text.
	drafts := map[string]*draft{}
	var draftOrder []*draft
	finishedTools := map[string]bool{}
	if opts.GetIncludeToolDetails() && !opts.GetIncludePendingApprovals() {
		for _, ev := range source.GetEvents() {
			if call := ev.GetToolCallFinished(); call != nil {
				finishedTools[call.GetId()] = true
			}
		}
	}
	var completed *harnessv1.Message
	for _, ev := range source.GetEvents() {
		previous := completed
		completed = ev.GetMessageCompleted().GetMessage()
		switch payload := ev.GetEvent().(type) {
		case *harnessv1.ChatEvent_MessageStarted:
			if msg := payload.MessageStarted.GetMessage(); msg.GetId() != "" {
				d := &draft{message: msg}
				for _, part := range msg.GetParts() {
					d.chunks = append(d.chunks, part.GetText())
				}
				drafts[msg.GetId()] = d
				draftOrder = append(draftOrder, d)
			}
		case *harnessv1.ChatEvent_MessageDelta:
			delta := payload.MessageDelta
			d := drafts[delta.GetMessageId()]
			if d == nil {
				d = &draft{message: &harnessv1.Message{
					Id: delta.GetMessageId(), Author: harnessv1.MessageAuthor_MESSAGE_AUTHOR_AGENT, CreatedAt: ev.GetCreatedAt(),
				}}
				drafts[delta.GetMessageId()] = d
				draftOrder = append(draftOrder, d)
			}
			if !delta.GetAppend() {
				d.chunks = nil
			}
			d.chunks = append(d.chunks, delta.GetText())
		case *harnessv1.ChatEvent_MessageCompleted:
			delete(drafts, completed.GetId())
		case *harnessv1.ChatEvent_SubAgentFinding:
			finding := payload.SubAgentFinding
			// The normalizer emits a finding immediately after the matching
			// member message; that text is already captured from messages.
			if previous != nil && previous.GetAgentName() == finding.GetAgentName() {
				continue
			}
			finding.Parts = filterParts(finding.GetParts(), opts.GetIncludeAttachments())
			if len(finding.Parts) > 0 {
				view.Events = append(view.Events, ev)
			}
		case *harnessv1.ChatEvent_ToolCallStarted:
			// An unfinished call may be waiting for approval, including
			// ask_user whose approval has no tool call ID to correlate.
			if opts.GetIncludeToolDetails() && (opts.GetIncludePendingApprovals() || finishedTools[payload.ToolCallStarted.GetId()]) {
				view.Events = append(view.Events, ev)
			}
		case *harnessv1.ChatEvent_ToolCallFinished:
			if opts.GetIncludeToolDetails() {
				view.Events = append(view.Events, ev)
			}
		}
	}
	for _, d := range draftOrder {
		if drafts[d.message.GetId()] != d {
			continue
		}
		if text := strings.Join(d.chunks, ""); text != "" {
			d.message.Parts = []*harnessv1.Part{{Content: &harnessv1.Part_Text{Text: text}}}
			view.Messages = append(view.Messages, d.message)
		}
	}
	for _, a := range decisions {
		if !opts.GetIncludeToolDetails() {
			a.Tools = nil
			if a.GetKind() == harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL {
				a.Title = "Tool approval"
				a.Description, a.Diff, a.DecisionReason = "", "", ""
			}
		}
		ev := &harnessv1.ChatEvent{CreatedAt: a.GetCreatedAt()}
		if a.GetState() == harnessv1.ApprovalState_APPROVAL_STATE_PENDING {
			ev.Event = &harnessv1.ChatEvent_ApprovalRequested{ApprovalRequested: a}
		} else {
			ev.Event = &harnessv1.ChatEvent_ApprovalDecided{ApprovalDecided: a}
		}
		view.Events = append(view.Events, ev)
	}
	return view
}

func filterParts(parts []*harnessv1.Part, includeFiles bool) []*harnessv1.Part {
	var out []*harnessv1.Part
	for _, part := range parts {
		switch part.GetContent().(type) {
		case *harnessv1.Part_Text:
			out = append(out, part)
		case *harnessv1.Part_File:
			if includeFiles {
				out = append(out, part)
			}
		}
	}
	return out
}

// captureAttachments replaces source references with metadata from this chat's
// upload rows. The immutable objects remain subject to normal S3 retention.
func captureAttachments(ctx context.Context, q *db.Queries, view *harnessv1.GetSharedViewResponse, owner, thread pgtype.UUID, share uuid.UUID) ([]pgtype.UUID, error) {
	var groups []*[]*harnessv1.Part
	for _, msg := range view.GetMessages() {
		groups = append(groups, &msg.Parts)
	}
	for _, ev := range view.GetEvents() {
		if f := ev.GetSubAgentFinding(); f != nil {
			groups = append(groups, &f.Parts)
		}
	}
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, parts := range groups {
		for _, part := range *parts {
			file := part.GetFile()
			if file == nil {
				continue
			}
			id, err := parseID(file.GetId())
			if err == nil && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.GetOwnedAttachments(ctx, db.GetOwnedAttachmentsParams{OwnerID: owner, ThreadID: thread, Ids: ids})
	if err != nil {
		return nil, err
	}
	files := make(map[string]*harnessv1.Attachment, len(rows))
	var grants []pgtype.UUID
	for _, row := range rows {
		id := uuid.UUID(row.ID.Bytes).String()
		file := &harnessv1.Attachment{Id: id, Name: row.Name, ContentType: row.ContentType, SizeBytes: row.SizeBytes, Expired: row.Expired}
		if !row.Expired {
			file.DownloadUrl = downloadRoute + share.String() + "/attachments/" + id
			grants = append(grants, row.ID)
		}
		files[id] = file
	}
	for _, parts := range groups {
		out := (*parts)[:0]
		for _, p := range *parts {
			if file := p.GetFile(); file != nil {
				captured := files[file.GetId()]
				if captured == nil {
					continue
				}
				p.Content = &harnessv1.Part_File{File: captured}
			}
			out = append(out, p)
		}
		*parts = out
	}
	return grants, nil
}
