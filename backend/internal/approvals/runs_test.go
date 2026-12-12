package approvals

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

type fakeRuns struct{}

func (fakeRuns) ListRuns(context.Context, *connect.Request[harnessv1.ListRunsRequest]) (*connect.Response[harnessv1.ListRunsResponse], error) {
	return connect.NewResponse(&harnessv1.ListRunsResponse{Runs: []*harnessv1.Run{{Id: "r1"}}}), nil
}

func (fakeRuns) CancelRun(_ context.Context, req *connect.Request[harnessv1.CancelRunRequest]) (*connect.Response[harnessv1.CancelRunResponse], error) {
	return connect.NewResponse(&harnessv1.CancelRunResponse{Run: &harnessv1.Run{Id: req.Msg.GetRunId()}}), nil
}

// InboxService is registered once, by the approvals module; its run RPCs are served by whoever WithRuns names.
func TestRunRPCsAreDelegated(t *testing.T) {
	serve := func(runs func() Runs) harnessv1connect.InboxServiceClient {
		path, h := harnessv1connect.NewInboxServiceHandler(&handler{runs: runs})
		mux := http.NewServeMux()
		mux.Handle(path, h)
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return harnessv1connect.NewInboxServiceClient(http.DefaultClient, srv.URL)
	}
	ctx := context.Background()

	with := serve(func() Runs { return fakeRuns{} })
	list, err := with.ListRuns(ctx, connect.NewRequest(&harnessv1.ListRunsRequest{}))
	if err != nil || len(list.Msg.Runs) != 1 || list.Msg.Runs[0].Id != "r1" {
		t.Fatalf("ListRuns = %v %v", list, err)
	}
	cancel, err := with.CancelRun(ctx, connect.NewRequest(&harnessv1.CancelRunRequest{RunId: "r2"}))
	if err != nil || cancel.Msg.Run.Id != "r2" {
		t.Fatalf("CancelRun = %v %v", cancel, err)
	}

	for name, runs := range map[string]func() Runs{"not configured": nil, "not ready": func() Runs { return nil }} {
		without := serve(runs)
		if _, err := without.ListRuns(ctx, connect.NewRequest(&harnessv1.ListRunsRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: ListRuns = %v", name, err)
		}
	}
}
