package automations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/server"
)

// The RPC layer over HTTP: the secret is returned once on create and on rotate, never again; refusals map to Connect codes.
func TestAutomationRPCs(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice"), e.user("bob")
	caller := alice
	identity := func(context.Context) (Identity, error) { return caller, nil }
	h := server.ServiceHandler(nil, func(s *connect.Server) {
		harnessv1connect.RegisterAutomationServiceHandler(s, &handler{svc: e.svc, identity: identity})
	})
	mux := http.NewServeMux()
	mux.Handle("/", h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := harnessv1connect.NewAutomationServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, srv.URL, connecthttp.WithReadMaxBytes(0))))
	ctx := context.Background()

	created, err := c.CreateAutomation(ctx, &harnessv1.CreateAutomationRequest{Automation: webhookAuto("alerts")})
	if err != nil || !strings.HasPrefix(created.WebhookSecret, "whsec_") || created.Automation.GetWebhook().GetUrl() == "" {
		t.Fatalf("create webhook: %v %v", created, err)
	}
	cron, err := c.CreateAutomation(ctx, &harnessv1.CreateAutomationRequest{Automation: schedule24("daily", "0 9 * * *", "UTC")})
	if err != nil || cron.WebhookSecret != "" {
		t.Fatalf("create schedule: %v %v", cron, err)
	}
	id := created.Automation.Id
	got, err := c.GetAutomation(ctx, &harnessv1.GetAutomationRequest{AutomationId: id})
	if err != nil || strings.Contains(got.String(), created.WebhookSecret) {
		t.Fatalf("get: %v %v", got, err)
	}
	rotated, err := c.RotateWebhookSecret(ctx, &harnessv1.RotateWebhookSecretRequest{AutomationId: id})
	if err != nil || rotated.Secret == "" || rotated.Secret == created.WebhookSecret {
		t.Fatalf("rotate: %v %v", rotated, err)
	}
	test, err := c.TestAutomation(ctx, &harnessv1.TestAutomationRequest{AutomationId: id, SamplePayload: mustPB(t, map[string]any{"commonLabels": map[string]any{"alertname": "Sample"}, "alerts": []any{}})})
	if err != nil || test.Run.TriggerDescription != "Test run" {
		t.Fatalf("test: %v %v", test, err)
	}
	e.execute(runOf2(t, e, test.Run.Id), `{"commonLabels":{"alertname":"Sample"},"alerts":[]}`)
	if sent := e.runner.sent(); len(sent) != 1 || sent[0].Text != "Alert Sample: []" {
		t.Fatalf("sent = %+v", sent)
	}
	runs, err := c.ListAutomationRuns(ctx, &harnessv1.ListAutomationRunsRequest{AutomationId: id})
	if err != nil || len(runs.Runs) != 1 {
		t.Fatalf("runs: %v %v", runs, err)
	}
	paused, err := c.PauseAutomation(ctx, &harnessv1.PauseAutomationRequest{AutomationId: id, Paused: true})
	if err != nil || !paused.Automation.Paused {
		t.Fatalf("pause: %v %v", paused, err)
	}
	list, err := c.ListAutomations(ctx, &harnessv1.ListAutomationsRequest{})
	if err != nil || len(list.Automations) != 2 {
		t.Fatalf("list: %v %v", list, err)
	}

	caller = bob
	if _, err := c.GetAutomation(ctx, &harnessv1.GetAutomationRequest{AutomationId: id}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("bob get: %v", err)
	}
	if _, err := c.DeleteAutomation(ctx, &harnessv1.DeleteAutomationRequest{AutomationId: id}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("bob delete: %v", err)
	}
	chatAgent := schedule24("x", "0 9 * * *", "UTC")
	chatAgent.Target = &harnessv1.AgentTarget{Name: generic.DefaultAgent.Name}
	if _, err := c.CreateAutomation(ctx, &harnessv1.CreateAutomationRequest{Automation: chatAgent}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("generic target: %v", err)
	}
	if _, err := c.GetAutomation(ctx, &harnessv1.GetAutomationRequest{AutomationId: "nope"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad id: %v", err)
	}
	caller = alice
	if _, err := c.DeleteAutomation(ctx, &harnessv1.DeleteAutomationRequest{AutomationId: id}); err != nil {
		t.Errorf("delete: %v", err)
	}

	identityFails := &handler{svc: e.svc}
	if _, err := identityFails.who(ctx); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("no identity: %v", err)
	}
}

func mustPB(t *testing.T, m map[string]any) *structpb.Struct {
	t.Helper()
	s, err := structpb.NewStruct(m)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
