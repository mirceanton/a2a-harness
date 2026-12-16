package automations

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect/v2"
	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	a2ahttp "github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

const (
	defaultPage = 50
	maxPage     = 200
)

// handler serves AutomationService, and the run half of InboxService through Runs (the approvals module
// registers InboxService and delegates ListRuns and CancelRun here).
type handler struct {
	harnessv1connect.UnimplementedAutomationServiceHandler
	svc      *Service
	identity IdentityFunc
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

// fail maps domain errors; anything unexpected is hidden from the caller (the interceptors log it).
func fail(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error()).WithCause(err)
	case errors.Is(err, errFinished):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	}
	return connect.NewError(connect.CodeInternal, "automation request failed")
}

func automationID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, connect.NewError(connect.CodeInvalidArgument, "automation_id must be a UUID")
	}
	return id, nil
}

// page reads the page size and the offset carried by the opaque token.
func page(size int32, token string) (limit, offset int32, err error) {
	limit = size
	if limit <= 0 {
		limit = defaultPage
	}
	limit = min(limit, maxPage)
	if token != "" {
		n, perr := strconv.ParseInt(token, 10, 32)
		if perr != nil || n < 0 {
			return 0, 0, connect.NewError(connect.CodeInvalidArgument, "invalid page_token")
		}
		offset = int32(n)
	}
	return limit, offset, nil
}

func nextToken(n int, limit, offset int32) string {
	if int32(n) == limit {
		return strconv.Itoa(int(offset + limit))
	}
	return ""
}

func (h *handler) CreateAutomation(ctx context.Context, req *harnessv1.CreateAutomationRequest) (*harnessv1.CreateAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	a, secret, err := h.svc.Create(ctx, who, req.GetAutomation())
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.CreateAutomationResponse{Automation: a, WebhookSecret: secret}, nil
}

func (h *handler) ListAutomations(ctx context.Context, req *harnessv1.ListAutomationsRequest) (*harnessv1.ListAutomationsResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	limit, offset, err := page(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	list, err := h.svc.List(ctx, who, limit, offset)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.ListAutomationsResponse{Automations: list, NextPageToken: nextToken(len(list), limit, offset)}, nil
}

func (h *handler) GetAutomation(ctx context.Context, req *harnessv1.GetAutomationRequest) (*harnessv1.GetAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Get(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.GetAutomationResponse{Automation: a}, nil
}

func (h *handler) UpdateAutomation(ctx context.Context, req *harnessv1.UpdateAutomationRequest) (*harnessv1.UpdateAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Update(ctx, who, req.GetAutomation())
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.UpdateAutomationResponse{Automation: a}, nil
}

func (h *handler) DeleteAutomation(ctx context.Context, req *harnessv1.DeleteAutomationRequest) (*harnessv1.DeleteAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	if err := h.svc.Delete(ctx, who, id); err != nil {
		return nil, fail(err)
	}
	return &harnessv1.DeleteAutomationResponse{}, nil
}

func (h *handler) PauseAutomation(ctx context.Context, req *harnessv1.PauseAutomationRequest) (*harnessv1.PauseAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	a, err := h.svc.Pause(ctx, who, id, req.GetPaused())
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.PauseAutomationResponse{Automation: a}, nil
}

func (h *handler) RotateWebhookSecret(ctx context.Context, req *harnessv1.RotateWebhookSecretRequest) (*harnessv1.RotateWebhookSecretResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	secret, err := h.svc.RotateSecret(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.RotateWebhookSecretResponse{Secret: secret}, nil
}

func (h *handler) TestAutomation(ctx context.Context, req *harnessv1.TestAutomationRequest) (*harnessv1.TestAutomationResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	var sample []byte
	if p := req.GetSamplePayload(); p != nil {
		if sample, err = p.MarshalJSON(); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "sample_payload is not valid")
		}
	}
	run, err := h.svc.Test(ctx, who, id, sample)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.TestAutomationResponse{Run: run}, nil
}

func (h *handler) ListAutomationRuns(ctx context.Context, req *harnessv1.ListAutomationRunsRequest) (*harnessv1.ListAutomationRunsResponse, error) {
	who, err := h.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := automationID(req.GetAutomationId())
	if err != nil {
		return nil, err
	}
	limit, offset, err := page(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	runs, err := h.svc.ListRuns(ctx, who, id, limit, offset, statesFor(req.GetState()), afterOf(req.GetStartedAfter()))
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.ListAutomationRunsResponse{Runs: runs, NextPageToken: nextToken(len(runs), limit, offset)}, nil
}

// afterOf converts an optional lower-bound timestamp for the run queries.
func afterOf(ts *timestamppb.Timestamp) pgtype.Timestamptz {
	if ts == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: ts.AsTime(), Valid: true}
}

// ---- InboxService: runs ----------------------------------------------------------------------------------

// Runs serves ListRuns, GetRun and CancelRun for the approvals module's InboxService handler.
type Runs struct {
	svc      *Service
	identity IdentityFunc
}

func (r *Runs) who(ctx context.Context) (Identity, error) {
	h := handler{identity: r.identity}
	return h.who(ctx)
}

// ListRuns returns the caller's runs, newest first, optionally only those in one state.
func (r *Runs) ListRuns(ctx context.Context, req *harnessv1.ListRunsRequest) (*harnessv1.ListRunsResponse, error) {
	who, err := r.who(ctx)
	if err != nil {
		return nil, err
	}
	limit, offset, err := page(req.GetPageSize(), req.GetPageToken())
	if err != nil {
		return nil, err
	}
	p := db.ListRunViewsParams{OwnerID: pg(who.UserID), States: statesFor(req.GetState()), StartedAfter: afterOf(req.GetStartedAfter()), PageSize: limit, PageOffset: offset}
	if chat := req.GetChatId(); chat != "" {
		id, err := uuid.Parse(chat)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "chat_id must be a UUID")
		}
		p.ThreadID = pg(id)
	}
	runs, err := r.svc.views(ctx, p)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.ListRunsResponse{Runs: runs, NextPageToken: nextToken(len(runs), limit, offset)}, nil
}

// GetRun returns one of the caller's runs; a run that is not theirs is NotFound.
func (r *Runs) GetRun(ctx context.Context, req *harnessv1.GetRunRequest) (*harnessv1.GetRunResponse, error) {
	who, err := r.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetRunId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "run_id must be a UUID")
	}
	run, err := r.svc.q.GetRun(ctx, pg(id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && fromPG(run.OwnerID) != who.UserID) {
		return nil, fail(ErrNotFound)
	}
	if err != nil {
		return nil, fail(err)
	}
	proto, err := r.svc.runProto(ctx, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.GetRunResponse{Run: proto}, nil
}

// CancelRun cancels a run. Its owner or an administrator may.
func (r *Runs) CancelRun(ctx context.Context, req *harnessv1.CancelRunRequest) (*harnessv1.CancelRunResponse, error) {
	who, err := r.who(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetRunId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "run_id must be a UUID")
	}
	run, err := r.svc.CancelRun(ctx, who, id)
	if err != nil {
		return nil, fail(err)
	}
	return &harnessv1.CancelRunResponse{Run: run}, nil
}

var errFinished = errors.New("the run has already ended")

// CancelRun stops a run: a queued one never starts, a started one has its task canceled at the agent (which also
// settles its pending approvals). Canceling a run that already ended returns it unchanged.
func (s *Service) CancelRun(ctx context.Context, who Identity, id uuid.UUID) (*harnessv1.Run, error) {
	run, err := s.q.GetRun(ctx, pg(id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && fromPG(run.OwnerID) != who.UserID && !who.IsAdmin) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !finalState(run.State) {
		if run.ThreadID.Valid {
			if err := s.cancelTask(ctx, who, run); err != nil {
				return nil, err
			}
		}
		// Whatever the agent said, the owner asked for the end: a run still open is closed now.
		if _, err := s.q.FinishRun(ctx, db.FinishRunParams{ID: run.ID, State: runCanceled}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	return s.runProto(ctx, id)
}

// cancelTask cancels the run's task at the agent; a task that is already gone is fine.
func (s *Service) cancelTask(ctx context.Context, who Identity, run db.Run) error {
	runner := s.runner()
	if runner == nil {
		return ErrUnavailable
	}
	token := ""
	if who.Token != nil {
		token, _ = who.Token()
	}
	err := runner.Cancel(ctx, fromPG(run.OwnerID), fromPG(run.ThreadID), token)
	if err != nil && !isGone(err) {
		s.cfg.Logger.Warn("cancel run task", "run", fromPG(run.ID), "error", err)
		return ErrUnavailable
	}
	return nil
}

func (s *Service) runProto(ctx context.Context, id uuid.UUID) (*harnessv1.Run, error) {
	runs, err := s.views(ctx, db.ListRunViewsParams{ID: pg(id), States: []string{}, PageSize: 1})
	if err != nil || len(runs) == 0 {
		return nil, errors.Join(err, ErrNotFound)
	}
	return runs[0], nil
}

// isGone reports that the agent has no task to cancel any more (it ended, or its record is gone).
func isGone(err error) bool {
	return errors.Is(err, a2ahttp.ErrNotFound) || errors.Is(err, sdk.ErrTaskNotCancelable)
}
