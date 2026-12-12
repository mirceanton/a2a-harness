// Package approvals turns input-required A2A tasks into approvals the chat's owner decides, resumes the
// paused task with the decision, expires approvals nobody answers and audits every step.
//
// Kagent never expires a pause itself (S3), so the decision, an admin's cancel and the expiry job all race for
// one database transition (PENDING to a final state). Whoever wins sends its message to the agent; the others
// see the new state and do nothing.
package approvals

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// DefaultTTL is how long an approval waits for its owner.
const DefaultTTL = 24 * time.Hour

// Reasons sent to the agent and stored with the decision.
const (
	expiredReason  = "Approval expired"
	rejectedReason = "Rejected by the owner"
)

// Domain errors; the RPC layer maps them to Connect codes.
var (
	ErrNotFound    = errors.New("approval not found")
	ErrForbidden   = errors.New("only the chat's owner can decide an approval")
	ErrWrongKind   = errors.New("this approval does not take that kind of decision")
	ErrBadAnswers  = errors.New("one answer per question is required")
	ErrUnavailable = errors.New("the agent connection is unavailable")
	ErrBusy        = errors.New("the chat is busy; try again")
)

// StateError means the approval is no longer pending: it was decided, cancelled, expired, or its task finished.
type StateError struct{ State harnessv1.ApprovalState }

func (e *StateError) Error() string {
	return fmt.Sprintf("approval is no longer pending (%s)", e.State)
}

// Notifier tells a user an approval needs them. It is optional (T20 connects it); errors are logged only.
type Notifier interface {
	ApprovalNeeded(ctx context.Context, ownerID, approvalID, threadID uuid.UUID, title string) error
}

// Responder resumes or cancels paused tasks at the agent (a2a.Tracker implements it).
type Responder interface {
	RespondToolApproval(ctx context.Context, owner, thread uuid.UUID, taskID, token string, decisions []a2ahttp.ToolDecision) (*a2ahttp.Run, error)
	RespondAskUser(ctx context.Context, owner, thread uuid.UUID, taskID, token, requestID string, answers [][]string) (*a2ahttp.Run, error)
	Cancel(ctx context.Context, owner, thread uuid.UUID, token string) error
}

// Identity is the authenticated caller.
type Identity struct {
	UserID  uuid.UUID
	IsAdmin bool
	// Token returns the caller's access token for calls to the gateway.
	Token func() (string, error)
	// Via names the automatic mechanism deciding on the owner's behalf (an automation policy), or is empty for a
	// person. It is written to the audit entry so automatic decisions are traceable.
	Via string
}

func (i Identity) token() (string, error) {
	if i.Token == nil {
		return "", nil
	}
	return i.Token()
}

// Config configures a Service.
type Config struct {
	Pool *pgxpool.Pool
	// Responder is resolved per call: the a2a module may be disabled or not yet started.
	Responder func() Responder
	Notifier  Notifier
	// TTL defaults to DefaultTTL.
	TTL    time.Duration
	Now    func() time.Time
	Logger *slog.Logger
}

// Service owns the approval lifecycle.
type Service struct {
	cfg    Config
	q      *db.Queries
	events *a2ahttp.Store
}

// New creates the service.
func New(cfg Config) *Service {
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	q := db.New(cfg.Pool)
	return &Service{cfg: cfg, q: q, events: a2ahttp.NewStore(cfg.Pool, q)}
}

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func fromPG(id pgtype.UUID) uuid.UUID { return uuid.UUID(id.Bytes) }

// record is an approval with the A2A coordinates needed to answer it.
type record struct {
	db.Approval
	thread     uuid.UUID
	a2aTaskID  string
	a2aContext string
}

func (s *Service) load(ctx context.Context, id uuid.UUID) (record, error) {
	r, err := s.q.GetApproval(ctx, pg(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return record{}, ErrNotFound
	}
	if err != nil {
		return record{}, err
	}
	return record{Approval: approvalOf(r), thread: fromPG(r.ThreadID), a2aTaskID: r.A2aTaskID, a2aContext: r.A2aContextID}, nil
}

func approvalOf(r db.GetApprovalRow) db.Approval {
	return db.Approval{ID: r.ID, TaskID: r.TaskID, OwnerID: r.OwnerID, RequestingAgent: r.RequestingAgent, Title: r.Title,
		Description: r.Description, Diff: r.Diff, State: r.State, ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt,
		Kind: r.Kind, Fingerprint: r.Fingerprint, RequestID: r.RequestID, Tools: r.Tools, Questions: r.Questions,
		MemberAgent: r.MemberAgent, DecisionReason: r.DecisionReason}
}

// Get returns one of the caller's approvals.
func (s *Service) Get(ctx context.Context, who Identity, id uuid.UUID) (*harnessv1.Approval, error) {
	rec, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if fromPG(rec.OwnerID) != who.UserID {
		return nil, ErrNotFound // other people's approvals do not exist, admins included
	}
	return s.toCallerProto(ctx, rec, who.UserID)
}

func (s *Service) toCallerProto(ctx context.Context, rec record, caller uuid.UUID) (*harnessv1.Approval, error) {
	a, err := toProto(rec)
	if err != nil {
		return nil, err
	}
	user, err := s.q.GetUser(ctx, rec.OwnerID)
	if err != nil {
		return nil, err
	}
	a.IsOwn = fromPG(rec.OwnerID) == caller
	a.OwnerDisplayName = user.DisplayName
	if a.OwnerDisplayName == "" {
		a.OwnerDisplayName = user.Username
	}
	if !a.IsOwn {
		redactArgs(a)
	}
	return a, nil
}

// ListOptions narrow a listing.
type ListOptions struct {
	// Chat limits the list to one chat when set.
	Chat           *uuid.UUID
	IncludeDecided bool
	AllUsers       bool
	Limit, Offset  int32
}

// List returns the caller's approvals, pending ones first (soonest expiry first), and the pending total.
func (s *Service) List(ctx context.Context, who Identity, o ListOptions) ([]*harnessv1.Approval, int64, error) {
	if o.AllUsers && !who.IsAdmin {
		return nil, 0, ErrForbidden
	}
	p := db.ListApprovalsForOwnerParams{AllUsers: o.AllUsers, OwnerID: pg(who.UserID), IncludeDecided: o.IncludeDecided, PageSize: o.Limit, PageOffset: o.Offset}
	if o.Chat != nil {
		p.ChatID = pg(*o.Chat)
	}
	rows, err := s.q.ListApprovalsForOwner(ctx, p)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*harnessv1.Approval, 0, len(rows))
	for _, r := range rows {
		a, err := toProto(record{Approval: approvalOfList(r), thread: fromPG(r.ThreadID), a2aTaskID: r.A2aTaskID, a2aContext: r.A2aContextID})
		if err != nil {
			return nil, 0, err
		}
		a.IsOwn = fromPG(r.OwnerID) == who.UserID
		a.OwnerDisplayName = r.OwnerDisplayName
		if a.OwnerDisplayName == "" {
			a.OwnerDisplayName = r.OwnerUsername
		}
		if !a.IsOwn {
			redactArgs(a)
		}
		out = append(out, a)
	}
	var total int64
	if o.AllUsers {
		total, err = s.q.CountAllPendingApprovals(ctx)
	} else {
		total, err = s.q.CountPendingApprovals(ctx, pg(who.UserID))
	}
	return out, total, err
}

func approvalOfList(r db.ListApprovalsForOwnerRow) db.Approval {
	return db.Approval{ID: r.ID, TaskID: r.TaskID, OwnerID: r.OwnerID, RequestingAgent: r.RequestingAgent, Title: r.Title, Description: r.Description, Diff: r.Diff, State: r.State, ExpiresAt: r.ExpiresAt, CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt, Kind: r.Kind, Fingerprint: r.Fingerprint, RequestID: r.RequestID, Tools: r.Tools, Questions: r.Questions, MemberAgent: r.MemberAgent, DecisionReason: r.DecisionReason}
}

// owned loads an approval the caller owns that still waits for a decision of this kind.
func (s *Service) owned(ctx context.Context, who Identity, id uuid.UUID, kind harnessv1.ApprovalKind) (record, error) {
	rec, err := s.load(ctx, id)
	if err != nil {
		return rec, err
	}
	if fromPG(rec.OwnerID) != who.UserID {
		if who.IsAdmin {
			return rec, ErrForbidden // admins may cancel, never decide
		}
		return rec, ErrNotFound
	}
	if kindOf(rec.Kind) != kind {
		return rec, ErrWrongKind
	}
	return rec, s.requirePending(ctx, rec)
}

// requirePending reports the stored state when it is final, and settles an approval that is past its time.
func (s *Service) requirePending(ctx context.Context, rec record) error {
	if rec.State != "PENDING" {
		return &StateError{State: stateOf(rec.State)}
	}
	if !rec.ExpiresAt.Time.After(s.cfg.Now()) {
		if err := s.expire(ctx, rec); err != nil {
			return err
		}
		return &StateError{State: harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED}
	}
	return nil
}

// Approve lets the owner approve every pending tool call of the approval.
func (s *Service) Approve(ctx context.Context, who Identity, id uuid.UUID) (*harnessv1.Approval, error) {
	return s.decideTools(ctx, who, id, true, "")
}

// ApproveWithReason approves like Approve and records why; automation policies use it to say who decided.
func (s *Service) ApproveWithReason(ctx context.Context, who Identity, id uuid.UUID, reason string) (*harnessv1.Approval, error) {
	return s.decideTools(ctx, who, id, true, reason)
}

// Reject lets the owner reject every pending tool call; the reason reaches the model.
func (s *Service) Reject(ctx context.Context, who Identity, id uuid.UUID, reason string) (*harnessv1.Approval, error) {
	return s.decideTools(ctx, who, id, false, reason)
}

func (s *Service) decideTools(ctx context.Context, who Identity, id uuid.UUID, approve bool, reason string) (*harnessv1.Approval, error) {
	rec, err := s.owned(ctx, who, id, harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL)
	if err != nil {
		return nil, err
	}
	tools, err := toolsOf(rec.Tools)
	if err != nil {
		return nil, err
	}
	if !approve && reason == "" {
		reason = rejectedReason
	}
	decisions := make([]a2ahttp.ToolDecision, 0, len(tools))
	for _, t := range tools {
		decisions = append(decisions, a2ahttp.ToolDecision{ID: t.GetId(), Approved: approve, Reason: reason})
	}
	to, action := "APPROVED", "approve"
	if !approve {
		to, action = "REJECTED", "reject"
	}
	return s.settle(ctx, rec, outcome{to: to, action: action, actor: who.UserID, reason: reason, via: who.Via, send: func(ctx context.Context, r Responder) error {
		token, err := who.token()
		if err != nil {
			return err
		}
		_, err = r.RespondToolApproval(ctx, who.UserID, rec.thread, rec.a2aTaskID, token, decisions)
		return err
	}})
}

// Answer lets the owner answer the questions of an ask_user approval, one answer list per question.
func (s *Service) Answer(ctx context.Context, who Identity, id uuid.UUID, answers [][]string) (*harnessv1.Approval, error) {
	rec, err := s.owned(ctx, who, id, harnessv1.ApprovalKind_APPROVAL_KIND_ASK_USER)
	if err != nil {
		return nil, err
	}
	questions, err := questionsOf(rec.Questions)
	if err != nil {
		return nil, err
	}
	if len(answers) != len(questions) {
		return nil, ErrBadAnswers
	}
	return s.settle(ctx, rec, outcome{to: "APPROVED", action: "answer", actor: who.UserID, send: func(ctx context.Context, r Responder) error {
		token, err := who.token()
		if err != nil {
			return err
		}
		_, err = r.RespondAskUser(ctx, who.UserID, rec.thread, rec.a2aTaskID, token, rec.RequestID, answers)
		return err
	}})
}

// Cancel cancels the waiting task. Its owner or an administrator may do it.
func (s *Service) Cancel(ctx context.Context, who Identity, id uuid.UUID) (*harnessv1.Approval, error) {
	rec, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	if fromPG(rec.OwnerID) != who.UserID && !who.IsAdmin {
		return nil, ErrNotFound
	}
	if rec.State != "PENDING" {
		return nil, &StateError{State: stateOf(rec.State)}
	}
	return s.settle(ctx, rec, outcome{to: "CANCELED", action: "cancel", actor: who.UserID, via: who.Via, send: func(ctx context.Context, r Responder) error {
		token, err := who.token()
		if err != nil {
			return err
		}
		return r.Cancel(ctx, fromPG(rec.OwnerID), rec.thread, token)
	}})
}

// outcome is a decision on a pending approval.
type outcome struct {
	to, action string
	actor      uuid.UUID
	reason     string
	via        string
	send       func(context.Context, Responder) error
}

// settle moves the approval to its final state first (the race guard), then tells the agent. A failure to
// tell the agent puts the approval back so it can be decided again; a task that already finished (Kagent's
// -32004) leaves it expired, since nothing is waiting any more.
func (s *Service) settle(ctx context.Context, rec record, o outcome) (*harnessv1.Approval, error) {
	responder := s.responder()
	if responder == nil {
		return nil, ErrUnavailable
	}
	row, err := s.q.TransitionApproval(ctx, db.TransitionApprovalParams{ID: rec.ID, FromState: "PENDING", ToState: o.to, Reason: o.reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, s.lostRace(ctx, rec)
	}
	if err != nil {
		return nil, err
	}
	err = o.send(ctx, responder)
	switch {
	case err == nil:
	case isFinished(err):
		s.finish(ctx, rec, o.to, "EXPIRED", "task finished")
		return nil, &StateError{State: harnessv1.ApprovalState_APPROVAL_STATE_EXPIRED}
	case errors.Is(err, a2ahttp.ErrBusy):
		s.revert(ctx, rec, o.to)
		return nil, ErrBusy
	default:
		s.revert(ctx, rec, o.to)
		return nil, err
	}
	rec.Approval = row
	s.record(ctx, rec, o.action, o.actor, o.reason, o.via)
	return s.toCallerProto(ctx, rec, o.actor)
}

func isFinished(err error) bool {
	return a2ahttp.IsAlreadyDecided(err) || errors.Is(err, a2a.ErrTaskNotCancelable)
}

func (s *Service) lostRace(ctx context.Context, rec record) error {
	cur, err := s.load(ctx, fromPG(rec.ID))
	if err != nil {
		return err
	}
	return &StateError{State: stateOf(cur.State)}
}

func (s *Service) revert(ctx context.Context, rec record, from string) {
	if _, err := s.q.RevertApproval(context.WithoutCancel(ctx), db.RevertApprovalParams{ID: rec.ID, FromState: from}); err != nil {
		s.cfg.Logger.Error("revert approval after a failed send", "approval", fromPG(rec.ID), "error", err)
	}
}

// finish records that the task ended without our message: from is the state we had claimed.
func (s *Service) finish(ctx context.Context, rec record, from, to, reason string) {
	ctx = context.WithoutCancel(ctx)
	row, err := s.q.TransitionApproval(ctx, db.TransitionApprovalParams{ID: rec.ID, FromState: from, ToState: to, Reason: reason})
	if err != nil {
		s.cfg.Logger.Error("settle approval of a finished task", "approval", fromPG(rec.ID), "error", err)
		return
	}
	rec.Approval = row
	s.record(ctx, rec, "expire", uuid.Nil, reason, "")
}

// expire rejects a pending approval nobody answered (ask_user pauses have no refusal, so their task is cancelled).
func (s *Service) expire(ctx context.Context, rec record) error {
	reason := expiredReason
	o := outcome{to: "EXPIRED", action: "expire", reason: reason}
	switch kindOf(rec.Kind) {
	case harnessv1.ApprovalKind_APPROVAL_KIND_TOOL_APPROVAL:
		tools, err := toolsOf(rec.Tools)
		if err != nil {
			return err
		}
		decisions := make([]a2ahttp.ToolDecision, 0, len(tools))
		for _, t := range tools {
			decisions = append(decisions, a2ahttp.ToolDecision{ID: t.GetId(), Reason: reason})
		}
		o.send = func(ctx context.Context, r Responder) error {
			_, err := r.RespondToolApproval(ctx, fromPG(rec.OwnerID), rec.thread, rec.a2aTaskID, "", decisions)
			return err
		}
	default:
		o.send = func(ctx context.Context, r Responder) error {
			return r.Cancel(ctx, fromPG(rec.OwnerID), rec.thread, "")
		}
	}
	_, err := s.settle(ctx, rec, o)
	var st *StateError
	if errors.As(err, &st) {
		return nil // someone else decided first, or the task had finished: nothing is left to expire
	}
	return err
}

// Expire expires one approval if it is still pending and due.
func (s *Service) Expire(ctx context.Context, id uuid.UUID) error {
	rec, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if rec.State != "PENDING" || rec.ExpiresAt.Time.After(s.cfg.Now()) {
		return nil
	}
	return s.expire(ctx, rec)
}

// ExpireDue expires the approvals past their time and reports how many it settled; a failure on one is logged
// and the rest still run, and the next sweep retries it.
func (s *Service) ExpireDue(ctx context.Context, limit int32) (int, error) {
	ids, err := s.q.ListDueApprovals(ctx, db.ListDueApprovalsParams{Now: pgTime(s.cfg.Now()), RowLimit: limit})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if err := s.Expire(ctx, fromPG(id)); err != nil {
			s.cfg.Logger.Warn("expire approval", "approval", fromPG(id), "error", err)
			continue
		}
		n++
	}
	return n, nil
}

func (s *Service) responder() Responder {
	if s.cfg.Responder == nil {
		return nil
	}
	return s.cfg.Responder()
}

// record writes the audit entry and the chat event for a finished transition. Neither may undo the decision.
func (s *Service) record(ctx context.Context, rec record, action string, actor uuid.UUID, reason, via string) {
	ctx = context.WithoutCancel(ctx)
	details := fmt.Sprintf(`{"kind":%q,"agent":%q,"member":%q,"reason":%q,"chat":%q,"via":%q}`, rec.Kind, rec.RequestingAgent, rec.MemberAgent, reason, rec.thread, via)
	entry := db.CreateAuditLogEntryParams{Action: "approval." + action, SubjectType: "approval", SubjectID: fromPG(rec.ID).String(), Details: []byte(details)}
	if actor != uuid.Nil {
		entry.ActorID = pg(actor)
	}
	if _, err := s.q.CreateAuditLogEntry(ctx, entry); err != nil {
		s.cfg.Logger.Error("audit approval", "approval", fromPG(rec.ID), "action", action, "error", err)
	}
	if action != "create" { // the normalizer already put approval_requested into the chat
		s.emitDecided(ctx, rec)
	}
}

func (s *Service) emitDecided(ctx context.Context, rec record) {
	a, err := toProto(rec)
	if err != nil {
		s.cfg.Logger.Error("encode approval event", "approval", fromPG(rec.ID), "error", err)
		return
	}
	ev := &harnessv1.ChatEvent{CreatedAt: timestamppb.New(s.cfg.Now()), Event: &harnessv1.ChatEvent_ApprovalDecided{ApprovalDecided: a}}
	if err := s.events.Commit(ctx, rec.thread, nil, "", []*harnessv1.ChatEvent{ev}); err != nil {
		s.cfg.Logger.Error("store approval event", "approval", fromPG(rec.ID), "error", err)
	}
}

func pgTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
