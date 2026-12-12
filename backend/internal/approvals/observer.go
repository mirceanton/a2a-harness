package approvals

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// TaskUpdated implements a2a.Observer. A task that pauses with a tool_approval_request or ask_user_request
// becomes an approval (team members' pauses arrive the same way, flat on the lead's task, S2); a task that
// ends while an approval is still pending settles it.
func (s *Service) TaskUpdated(ctx context.Context, info a2ahttp.TaskInfo) {
	ctx = context.WithoutCancel(ctx)
	switch {
	case info.State == a2a.TaskStateInputRequired:
		if p := info.Pause; p != nil && p.Kind != harnessv1.ApprovalKind_APPROVAL_KIND_UNSPECIFIED {
			if err := s.create(ctx, info); err != nil {
				s.cfg.Logger.Error("create approval", "task", info.TaskID, "error", err)
			}
		}
	case info.State.Terminal():
		s.taskEnded(ctx, info)
	}
}

// fingerprint identifies one pause so a repeated snapshot of it (reconnects, reconciles) creates nothing new.
func fingerprint(p *a2ahttp.Pause) string {
	ids := make([]string, 0, len(p.Tools))
	for _, t := range p.Tools {
		ids = append(ids, t.GetId())
	}
	return fmt.Sprintf("%d|%s|%s", p.Kind, p.RequestID, strings.Join(ids, ","))
}

func (s *Service) create(ctx context.Context, info a2ahttp.TaskInfo) error {
	p := info.Pause
	thread, err := s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: pg(info.Thread), OwnerID: pg(info.Owner)})
	if err != nil {
		return err
	}
	task, err := s.events.OwnedTask(ctx, info.Owner, info.Thread, info.TaskID)
	if err != nil {
		return err
	}
	tools, err := encodeList(p.Tools)
	if err != nil {
		return err
	}
	questions, err := encodeList(p.Questions)
	if err != nil {
		return err
	}
	lead := thread.AgentName.String
	if lead == "" {
		lead = info.Agent.Name
	}
	member := ""
	if p.Agent != "" && p.Agent != lead {
		member = p.Agent // named from the team model / transfer_to_agent, not from the payload (S2)
	}
	title := titleOf(p)
	row, err := s.q.CreateApproval(ctx, db.CreateApprovalParams{
		TaskID: task.ID, OwnerID: pg(info.Owner), RequestingAgent: lead, MemberAgent: member, Title: title, Description: p.Hint,
		Kind: kindName(p.Kind), Fingerprint: fingerprint(p), RequestID: p.RequestID, Tools: tools, Questions: questions,
		ExpiresAt: pgTime(s.cfg.Now().Add(s.cfg.TTL)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // this pause already has an approval
	}
	if err != nil {
		return err
	}
	rec := record{Approval: row, thread: info.Thread, a2aTaskID: info.TaskID, a2aContext: info.ContextID}
	s.record(ctx, rec, "create", uuid.Nil, "", "")
	if s.cfg.Notifier != nil {
		if err := s.cfg.Notifier.ApprovalNeeded(ctx, info.Owner, fromPG(row.ID), info.Thread, title); err != nil {
			s.cfg.Logger.Warn("notify approval needed", "approval", fromPG(row.ID), "error", err)
		}
	}
	return nil
}

func titleOf(p *a2ahttp.Pause) string {
	var names []string
	if p.Kind == harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER {
		if len(p.Questions) > 0 {
			return p.Questions[0].GetQuestion()
		}
		return "Question"
	}
	for _, t := range p.Tools {
		names = append(names, t.GetName())
	}
	return strings.Join(names, ", ")
}

// taskEnded settles approvals whose task finished, failed or was cancelled without the app deciding them
// (for example cancelled from the chat). Decisions made through the service moved their row already.
func (s *Service) taskEnded(ctx context.Context, info a2ahttp.TaskInfo) {
	to, reason := "EXPIRED", "task finished"
	if info.State == a2a.TaskStateCanceled {
		to, reason = "CANCELED", "task canceled"
	}
	rows, err := s.q.ResolvePendingApprovalsForTask(ctx, db.ResolvePendingApprovalsForTaskParams{ToState: to, Reason: reason, A2aTaskID: info.TaskID})
	if err != nil {
		s.cfg.Logger.Error("settle approvals of an ended task", "task", info.TaskID, "error", err)
		return
	}
	for _, row := range rows {
		rec := record{Approval: row, thread: info.Thread, a2aTaskID: info.TaskID, a2aContext: info.ContextID}
		action := "expire"
		if to == "CANCELED" {
			action = "cancel"
		}
		s.record(ctx, rec, action, uuid.Nil, reason, "")
	}
}
