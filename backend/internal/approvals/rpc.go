package approvals

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect"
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
// the approvals handler delegates ListRuns and CancelRun to it.
type Runs interface {
	ListRuns(context.Context, *connect.Request[harnessv1.ListRunsRequest]) (*connect.Response[harnessv1.ListRunsResponse], error)
	CancelRun(context.Context, *connect.Request[harnessv1.CancelRunRequest]) (*connect.Response[harnessv1.CancelRunResponse], error)
}

// handler serves InboxService: the approval RPCs itself and the run RPCs through Runs.
type handler struct {
	harnessv1connect.UnimplementedInboxServiceHandler
	svc      *Service
	identity IdentityFunc
	runs     func() Runs
}

func (h *handler) ListRuns(ctx context.Context, req *connect.Request[harnessv1.ListRunsRequest]) (*connect.Response[harnessv1.ListRunsResponse], error) {
	if h.runs != nil {
		if r := h.runs(); r != nil {
			return r.ListRuns(ctx, req)
		}
	}
	return h.UnimplementedInboxServiceHandler.ListRuns(ctx, req)
}

func (h *handler) CancelRun(ctx context.Context, req *connect.Request[harnessv1.CancelRunRequest]) (*connect.Response[harnessv1.CancelRunResponse], error) {
	if h.runs != nil {
		if r := h.runs(); r != nil {
			return r.CancelRun(ctx, req)
		}
	}
	return h.UnimplementedInboxServiceHandler.CancelRun(ctx, req)
}

func (h *handler) who(ctx context.Context) (Identity, error) {
	if h.identity == nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication is not configured"))
	}
	id, err := h.identity(ctx)
	if err != nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
	}
	return id, nil
}

func approvalID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, errors.New("approval_id must be a UUID"))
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
		return connect.NewError(connect.CodeFailedPrecondition, state)
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, ErrForbidden):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, ErrWrongKind), errors.Is(err, ErrBadAnswers):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, ErrUnavailable):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, ErrBusy):
		return connect.NewError(connect.CodeAborted, err)
	}
	return connect.NewError(connect.CodeInternal, errors.New("approval request failed"))
}

func (h *handler) ListApprovals(ctx context.Context, req *connect.Request[harnessv1.ListApprovalsRequest]) (*connect.Response[harnessv1.ListApprovalsResponse], error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	o := ListOptions{IncludeDecided: req.Msg.GetIncludeDecided(), AllUsers: req.Msg.GetAllUsers(), Limit: req.Msg.GetPageSize()}
	if o.Limit <= 0 {
		o.Limit = defaultPage
	}
	o.Limit = min(o.Limit, maxPage)
	if c := req.Msg.GetChatId(); c != "" {
		chat, err := uuid.Parse(c)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("chat_id must be a UUID"))
		}
		o.Chat = &chat
	}
	if t := req.Msg.GetPageToken(); t != "" {
		n, err := strconv.ParseInt(t, 10, 32)
		if err != nil || n < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page_token"))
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
	return connect.NewResponse(res), nil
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

func (h *handler) GetApproval(ctx context.Context, req *connect.Request[harnessv1.GetApprovalRequest]) (*connect.Response[harnessv1.GetApprovalResponse], error) {
	who, id, err := h.call(ctx, req.Msg.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Get(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.GetApprovalResponse{Approval: a}), nil
}

func (h *handler) Approve(ctx context.Context, req *connect.Request[harnessv1.ApproveRequest]) (*connect.Response[harnessv1.ApproveResponse], error) {
	who, id, err := h.call(ctx, req.Msg.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Approve(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.ApproveResponse{Approval: a}), nil
}

func (h *handler) Reject(ctx context.Context, req *connect.Request[harnessv1.RejectRequest]) (*connect.Response[harnessv1.RejectResponse], error) {
	who, id, err := h.call(ctx, req.Msg.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Reject(ctx, who, id, req.Msg.GetReason())
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.RejectResponse{Approval: a}), nil
}

func (h *handler) AnswerApproval(ctx context.Context, req *connect.Request[harnessv1.AnswerApprovalRequest]) (*connect.Response[harnessv1.AnswerApprovalResponse], error) {
	who, id, err := h.call(ctx, req.Msg.GetApprovalId())
	if err != nil {
		return nil, err
	}
	answers := make([][]string, 0, len(req.Msg.GetAnswers()))
	for _, a := range req.Msg.GetAnswers() {
		answers = append(answers, a.GetValues())
	}
	a, err := h.svc.Answer(ctx, who, id, answers)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.AnswerApprovalResponse{Approval: a}), nil
}

func (h *handler) CancelApproval(ctx context.Context, req *connect.Request[harnessv1.CancelApprovalRequest]) (*connect.Response[harnessv1.CancelApprovalResponse], error) {
	who, id, err := h.call(ctx, req.Msg.GetApprovalId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Cancel(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return connect.NewResponse(&harnessv1.CancelApprovalResponse{Approval: a}), nil
}
