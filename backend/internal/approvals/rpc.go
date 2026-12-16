package approvals

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

// IdentityFunc resolves the caller from the request context; an error means unauthenticated.
type IdentityFunc func(ctx context.Context) (Identity, error)

const (
	defaultPage = 50
	maxPage     = 200
)

// Runs serves the run half of InboxService (automations, T22). A service can be registered only once, so
// the approvals handler delegates ListRuns, GetRun and CancelRun to it.
type Runs interface {
	ListRuns(context.Context, *harnessv1.ListRunsRequest) (*harnessv1.ListRunsResponse, error)
	GetRun(context.Context, *harnessv1.GetRunRequest) (*harnessv1.GetRunResponse, error)
	CancelRun(context.Context, *harnessv1.CancelRunRequest) (*harnessv1.CancelRunResponse, error)
}

// handler serves InboxService: the approval RPCs itself and the run RPCs through Runs.
type handler struct {
	harnessv1connect.UnimplementedInboxServiceHandler
	svc      *Service
	identity IdentityFunc
	runs     func() Runs
}

func (h *handler) ListRuns(ctx context.Context, req *harnessv1.ListRunsRequest) (*harnessv1.ListRunsResponse, error) {
	if h.runs != nil {
		if r := h.runs(); r != nil {
			return r.ListRuns(ctx, req)
		}
	}
	return h.UnimplementedInboxServiceHandler.ListRuns(ctx, req)
}

func (h *handler) GetRun(ctx context.Context, req *harnessv1.GetRunRequest) (*harnessv1.GetRunResponse, error) {
	if h.runs != nil {
		if r := h.runs(); r != nil {
			return r.GetRun(ctx, req)
		}
	}
	return h.UnimplementedInboxServiceHandler.GetRun(ctx, req)
}

func (h *handler) CancelRun(ctx context.Context, req *harnessv1.CancelRunRequest) (*harnessv1.CancelRunResponse, error) {
	if h.runs != nil {
		if r := h.runs(); r != nil {
			return r.CancelRun(ctx, req)
		}
	}
	return h.UnimplementedInboxServiceHandler.CancelRun(ctx, req)
}

func (h *handler) who(ctx context.Context) (Identity, error) {
	if h.identity == nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, "authentication is not configured")
	}
	id, err := h.identity(ctx)
	if err != nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, "sign in required")
	}
	return id, nil
}

func approvalID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, "approval_id must be a UUID")
	}
	return id, nil
}

// fail maps domain errors; anything unexpected is logged by the interceptors and hidden from the caller.
func fail(err error) error {
	var state *StateError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &state):
		return connect.NewError(connect.CodeFailedPrecondition, state.Error()).WithCause(state)
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrForbidden):
		return connect.NewError(connect.CodePermissionDenied, err.Error()).WithCause(err)
	case errors.Is(err, ErrWrongKind), errors.Is(err, ErrBadAnswers):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, ErrBusy):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	}
	return connect.NewError(connect.CodeInternal, "approval request failed")
}

func (h *handler) ListApprovals(ctx context.Context, req *harnessv1.ListApprovalsRequest) (*harnessv1.ListApprovalsResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	o := ListOptions{IncludeDecided: req.GetIncludeDecided(), AllUsers: req.GetAllUsers(), Limit: req.GetPageSize()}
	if o.Limit <= 0 {
		o.Limit = defaultPage
	}
	o.Limit = min(o.Limit, maxPage)
	if c := req.GetChatId(); c != "" {
		chat, err := uuid.Parse(c)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "chat_id must be a UUID")
		}
		o.Chat = &chat
	}
	if t := req.GetPageToken(); t != "" {
		n, err := strconv.ParseInt(t, 10, 32)
		if err != nil || n < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "invalid page_token")
		}
		o.Offset = int32(n)
	}
	list, total, err := h.svc.List(ctx, who, o)
	if err != nil {
		return nil, fail(err)
	}
	res := &harnessv1.ListApprovalsResponse{Approvals: list, TotalPending: int32(min(total, 1<<30))}
	if int32(len(list)) == o.Limit {
		res.NextPageToken = strconv.Itoa(int(o.Offset + o.Limit))
	}
	return res, nil
}

// call resolves the caller and the approval ID shared by every single-approval RPC.
func (h *handler) call(ctx context.Context, rawID string) (Identity, uuid.UUID, error) {
	who, err := h.who(ctx)
	if err != nil {
		return who, uuid.Nil, err
	}
	id, err := approvalID(rawID)
	return who, id, err
}

func (h *handler) GetApproval(ctx context.Context, req *harnessv1.GetApprovalRequest) (*harnessv1.GetApprovalResponse, error) {
	who, id, err := h.call(ctx, req.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Get(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.GetApprovalResponse{Approval: a}, nil
}

func (h *handler) Approve(ctx context.Context, req *harnessv1.ApproveRequest) (*harnessv1.ApproveResponse, error) {
	who, id, err := h.call(ctx, req.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Approve(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.ApproveResponse{Approval: a}, nil
}

func (h *handler) Reject(ctx context.Context, req *harnessv1.RejectRequest) (*harnessv1.RejectResponse, error) {
	who, id, err := h.call(ctx, req.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Reject(ctx, who, id, req.GetReason())
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.RejectResponse{Approval: a}, nil
}

func (h *handler) AnswerApproval(ctx context.Context, req *harnessv1.AnswerApprovalRequest) (*harnessv1.AnswerApprovalResponse, error) {
	who, id, err := h.call(ctx, req.GetApprovalId())
	if err != nil {
		return nil, err
	}
	answers := make([][]string, 0, len(req.GetAnswers()))
	for _, a := range req.GetAnswers() {
		answers = append(answers, a.GetValues())
	}
	a, err := h.svc.Answer(ctx, who, id, answers)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.AnswerApprovalResponse{Approval: a}, nil
}

func (h *handler) CancelApproval(ctx context.Context, req *harnessv1.CancelApprovalRequest) (*harnessv1.CancelApprovalResponse, error) {
	who, id, err := h.call(ctx, req.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Cancel(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.CancelApprovalResponse{Approval: a}, nil
}
