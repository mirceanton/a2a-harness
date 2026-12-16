package approvals

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

type fakeRuns struct{}

func (fakeRuns) ListRuns(context.Context, *harnessv1.ListRunsRequest) (*harnessv1.ListRunsResponse, error) {
	return &harnessv1.ListRunsResponse{Runs: []*harnessv1.Run{{Id: "r1"}}}, nil
}

func (fakeRuns) GetRun(_ context.Context, req *harnessv1.GetRunRequest) (*harnessv1.GetRunResponse, error) {
	return &harnessv1.GetRunResponse{Run: &harnessv1.Run{Id: req.GetRunId()}}, nil
}

func (fakeRuns) CancelRun(_ context.Context, req *harnessv1.CancelRunRequest) (*harnessv1.CancelRunResponse, error) {
	return &harnessv1.CancelRunResponse{Run: &harnessv1.Run{Id: req.GetRunId()}}, nil
}

// InboxService is registered once, by the approvals module; its run RPCs are served by whoever WithRuns names.
func TestRunRPCsAreDelegated(t *testing.T) {
	serve := func(runs func() Runs) harnessv1connect.InboxServiceClient {
		h := server.ServiceHandler(nil, func(s *connect.Server) {
			harnessv1connect.RegisterInboxServiceHandler(s, &handler{runs: runs})
		})
		mux := http.NewServeMux()
		mux.Handle("/", h)
		srv := httptest.NewServer(mux)
		t.Cleanup(srv.Close)
		return harnessv1connect.NewInboxServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))
	}
	ctx := context.Background()

	with := serve(func() Runs { return fakeRuns{} })
	list, err := with.ListRuns(ctx, &harnessv1.ListRunsRequest{})
	if err != nil || len(list.Runs) != 1 || list.Runs[0].Id != "r1" {
		t.Fatalf("ListRuns = %v %v", list, err)
	}
	get, err := with.GetRun(ctx, &harnessv1.GetRunRequest{RunId: "r3"})
	if err != nil || get.Run.Id != "r3" {
		t.Fatalf("GetRun = %v %v", get, err)
	}
	cancel, err := with.CancelRun(ctx, &harnessv1.CancelRunRequest{RunId: "r2"})
	if err != nil || cancel.Run.Id != "r2" {
		t.Fatalf("CancelRun = %v %v", cancel, err)
	}

	for name, runs := range map[string]func() Runs{"not configured": nil, "not ready": func() Runs { return nil }} {
		without := serve(runs)
		if _, err := without.ListRuns(ctx, &harnessv1.ListRunsRequest{}); connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: ListRuns = %v", name, err)
		}
		if _, err := without.GetRun(ctx, &harnessv1.GetRunRequest{}); connect.CodeOf(err) != connect.CodeUnimplemented {
			t.Errorf("%s: GetRun = %v", name, err)
		}
	}
}
