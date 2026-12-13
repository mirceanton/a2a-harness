package approvals

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ReadThreadSnapshot resolves approval states from the same transaction as the
// chat, without exposing viewer-specific owner attributes.
func ReadThreadSnapshot(ctx context.Context, q *db.Queries, owner, thread pgtype.UUID, includePending bool) ([]*harnessv1.Approval, error) {
	rows, err := q.ListThreadApprovals(ctx, db.ListThreadApprovalsParams{
		OwnerID: owner, ThreadID: thread, IncludePending: includePending,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*harnessv1.Approval, 0, len(rows))
	for _, row := range rows {
		a, err := toProto(record{Approval: row.Approval, thread: fromPG(thread), a2aTaskID: row.A2aTaskID})
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

var states = map[string]harnessv1.ApprovalState{
	"PENDING":  harnessv1.ApprovalState_APPROVAL_STATE_PENDING,
	"APPROVED": harnessv1.ApprovalState_APPROVAL_STATE_APPROVED,
	"REJECTED": harnessv1.ApprovalState_APPROVAL_STATE_REJECTED,
	"EXPIRED":  harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED,
	"CANCELED": harnessv1.ApprovalState_APPROVAL_STATE_CANCELED,
}

func stateOf(s string) harnessv1.ApprovalState { return states[s] }

func kindOf(s string) harnessv1.ApprovalKind {
	if s == "ASK_USER" {
		return harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER
	}
	return harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL
}

func kindName(k harnessv1.ApprovalKind) string {
	if k == harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER {
		return "ASK_USER"
	}
	return "TOOL_APPROVAL"
}

// encodeList stores messages as a JSON array of protojson objects.
func encodeList[T proto.Message](items []T) ([]byte, error) {
	raws := make([]json.RawMessage, 0, len(items))
	for _, it := range items {
		b, err := protojson.Marshal(it)
		if err != nil {
			return nil, err
		}
		raws = append(raws, b)
	}
	return json.Marshal(raws)
}

func toolsOf(b []byte) ([]*harnessv1.ApprovalTool, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(b, &raws); err != nil {
		return nil, fmt.Errorf("approval tools: %w", err)
	}
	out := make([]*harnessv1.ApprovalTool, 0, len(raws))
	for _, r := range raws {
		t := &harnessv1.ApprovalTool{}
		if err := protojson.Unmarshal(r, t); err != nil {
			return nil, fmt.Errorf("approval tool: %w", err)
		}
		out = append(out, t)
	}
	return out, nil
}

func questionsOf(b []byte) ([]*harnessv1.ApprovalQuestion, error) {
	var raws []json.RawMessage
	if err := json.Unmarshal(b, &raws); err != nil {
		return nil, fmt.Errorf("approval questions: %w", err)
	}
	out := make([]*harnessv1.ApprovalQuestion, 0, len(raws))
	for _, r := range raws {
		q := &harnessv1.ApprovalQuestion{}
		if err := protojson.Unmarshal(r, q); err != nil {
			return nil, fmt.Errorf("approval question: %w", err)
		}
		out = append(out, q)
	}
	return out, nil
}

// redactArgs hides the owner's tool arguments from other callers: an admin cancelling someone else's
// approval needs the tool name, not the payload, which can carry the owner's private data.
func redactArgs(a *harnessv1.Approval) {
	for _, t := range a.Tools {
		t.Args = nil
	}
}

// toProto renders an approval for the API. The agent shown is the team member that asked, else the chat's agent.
func toProto(r record) (*harnessv1.Approval, error) {
	tools, err := toolsOf(r.Tools)
	if err != nil {
		return nil, err
	}
	questions, err := questionsOf(r.Questions)
	if err != nil {
		return nil, err
	}
	agent := r.MemberAgent
	if agent == "" {
		agent = r.RequestingAgent
	}
	a := &harnessv1.Approval{
		Id: fromPG(r.ID).String(), ChatId: r.thread.String(), TaskId: r.a2aTaskID, AgentName: agent,
		Title: r.Title, Description: r.Description, State: stateOf(r.State), CreatedAt: timestamppb.New(r.CreatedAt.Time),
		ExpiresAt: timestamppb.New(r.ExpiresAt.Time), Origin: harnessv1.Origin_ORIGIN_CHAT,
		DecisionReason: r.DecisionReason, Kind: kindOf(r.Kind), Tools: tools, Questions: questions, RequestId: r.RequestID,
	}
	if r.Diff.Valid {
		a.Diff = r.Diff.String
	}
	if r.DecidedAt.Valid {
		a.DecidedAt = timestamppb.New(r.DecidedAt.Time)
	}
	return a, nil
}
