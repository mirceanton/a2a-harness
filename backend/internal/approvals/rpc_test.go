package approvals

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

// rpcEnv serves the handler with the caller named by a test header.
func rpcEnv(t *testing.T, e *env) harnessv1connect.InboxServiceClient {
	t.Helper()
	identity := func(ctx context.Context) (Identity, error) {
		// connect puts the request header in the context through the interceptor below.
		h, _ := ctx.Value(headerKey{}).(http.Header)
		id, err := uuid.Parse(h.Get("X-Test-User"))
		if err != nil {
			return Identity{}, err
		}
		return Identity{UserID: id, IsAdmin: h.Get("X-Test-Admin") != "", Token: func() (string, error) { return "tok", nil }}, nil
	}
	pass := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			return next(context.WithValue(ctx, headerKey{}, req.Header()), req)
		}
	})
	path, h := harnessv1connect.NewInboxServiceHandler(&handler{svc: e.svc, identity: identity}, connect.WithInterceptors(pass))
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return harnessv1connect.NewInboxServiceClient(http.DefaultClient, srv.URL)
}

type headerKey struct{}

func as[T any](user uuid.UUID, admin bool, msg *T) *connect.Request[T] {
	r := connect.NewRequest(msg)
	if user != uuid.Nil {
		r.Header().Set("X-Test-User", user.String())
	}
	if admin {
		r.Header().Set("X-Test-Admin", "1")
	}
	return r
}

func TestRPCsEnforceOwnershipAndMapErrors(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	owner, other, boss := e.user("alice"), e.user("mallory"), e.user("root")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	id := fromPG(ap.ID).String()
	client := rpcEnv(t, e)
	ctx := context.Background()
	code := connect.CodeOf

	if _, err := client.ListApprovals(ctx, connect.NewRequest(&harnessv1.ListApprovalsRequest{})); code(err) != connect.CodeUnauthenticated {
		t.Fatalf("anonymous: %v", err)
	}
	list, err := client.ListApprovals(ctx, as(owner, false, &harnessv1.ListApprovalsRequest{ChatId: thread.String()}))
	if err != nil || len(list.Msg.Approvals) != 1 || list.Msg.TotalPending != 1 || list.Msg.Approvals[0].GetId() != id {
		t.Fatalf("list: %v %v", list, err)
	}
	if _, err = client.ListApprovals(ctx, as(owner, false, &harnessv1.ListApprovalsRequest{ChatId: "nope"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad chat id: %v", err)
	}
	if l, _ := client.ListApprovals(ctx, as(other, false, &harnessv1.ListApprovalsRequest{})); len(l.Msg.Approvals) != 0 {
		t.Fatal("another user listed someone's approvals")
	}
	if _, err = client.GetApproval(ctx, as(other, false, &harnessv1.GetApprovalRequest{ApprovalId: id})); code(err) != connect.CodeNotFound {
		t.Fatalf("get by another user: %v", err)
	}
	if _, err = client.Approve(ctx, as(other, false, &harnessv1.ApproveRequest{ApprovalId: id})); code(err) != connect.CodeNotFound {
		t.Fatalf("approve by another user: %v", err)
	}
	if _, err = client.Approve(ctx, as(boss, true, &harnessv1.ApproveRequest{ApprovalId: id})); code(err) != connect.CodePermissionDenied {
		t.Fatalf("approve by an admin: %v", err)
	}
	if _, err = client.Approve(ctx, as(owner, false, &harnessv1.ApproveRequest{ApprovalId: "x"})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad id: %v", err)
	}
	if _, err = client.AnswerApproval(ctx, as(owner, false, &harnessv1.AnswerApprovalRequest{ApprovalId: id})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("answering a tool approval: %v", err)
	}
	got, err := client.Approve(ctx, as(owner, false, &harnessv1.ApproveRequest{ApprovalId: id}))
	if err != nil || got.Msg.Approval.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_APPROVED {
		t.Fatalf("approve: %v %v", got, err)
	}
	if _, err = client.Reject(ctx, as(owner, false, &harnessv1.RejectRequest{ApprovalId: id})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second decision: %v", err)
	}
	if g, err := client.GetApproval(ctx, as(owner, false, &harnessv1.GetApprovalRequest{ApprovalId: id})); err != nil || g.Msg.Approval.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_APPROVED {
		t.Fatalf("get: %v %v", g, err)
	}
}

func TestAdminListsAndCancelsOtherOwnersApproval(t *testing.T) {
	e := newEnv(t, nil)
	toolPause(e)
	e.k.unary = func(call) any {
		return &a2a.Task{ID: "task-a", ContextID: "ctx-a", Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}
	}
	owner, boss := e.user("alice"), e.user("root")
	thread := e.thread(owner, "gitops-fixer")
	ap := e.pause(owner, thread, "gitops-fixer")
	id := fromPG(ap.ID).String()
	client := rpcEnv(t, e)
	ctx := context.Background()
	if _, err := client.ListApprovals(ctx, as(owner, false, &harnessv1.ListApprovalsRequest{AllUsers: true})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("non-admin list all: %v", err)
	}
	own, err := client.ListApprovals(ctx, as(owner, false, &harnessv1.ListApprovalsRequest{}))
	if err != nil || own.Msg.Approvals[0].GetTools()[0].GetArgs() == nil {
		t.Fatalf("the owner sees the arguments: %v %v", own, err)
	}
	list, err := client.ListApprovals(ctx, as(boss, true, &harnessv1.ListApprovalsRequest{AllUsers: true}))
	if err != nil || len(list.Msg.Approvals) != 1 || list.Msg.TotalPending != 1 {
		t.Fatalf("admin list: %v %v", list, err)
	}
	a := list.Msg.Approvals[0]
	if a.GetId() != id || a.GetIsOwn() || a.GetOwnerDisplayName() == "" {
		t.Fatalf("owner metadata: %v", a)
	}
	if tools := a.GetTools(); len(tools) != 1 || tools[0].GetName() != "utils_calculate" || tools[0].GetArgs() != nil {
		t.Fatalf("an admin sees the tool name, not the owner's arguments: %v", tools)
	}
	if _, err := client.Approve(ctx, as(boss, true, &harnessv1.ApproveRequest{ApprovalId: id})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("admin approve: %v", err)
	}
	cancelled, err := client.CancelApproval(ctx, as(boss, true, &harnessv1.CancelApprovalRequest{ApprovalId: id}))
	if err != nil || cancelled.Msg.Approval.GetState() != harnessv1.ApprovalState_APPROVAL_STATE_CANCELED || cancelled.Msg.Approval.GetIsOwn() {
		t.Fatalf("admin cancel: %v %v", cancelled, err)
	}
	if cancelled.Msg.Approval.GetTools()[0].GetArgs() != nil {
		t.Fatalf("the cancel response leaks the owner's arguments: %v", cancelled.Msg.Approval.GetTools())
	}
	if len(e.k.callsOf("CancelTask")) != 1 || len(e.k.resumes(t)) != 0 {
		t.Fatal("cancelling cancels the task and does not approve")
	}
}
