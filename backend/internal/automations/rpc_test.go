package automations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/mirceanton/a2a-harness/backend/internal/chats/generic"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
)

// The RPC layer over HTTP: the secret is returned once on create and on rotate, never again; refusals map to Connect codes.
func TestAutomationRPCs(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.user("alice"), e.user("bob")
	caller := alice
	identity := func(context.Context) (Identity, error) { return caller, nil }
	path, h := harnessv1connect.NewAutomationServiceHandler(&handler{svc: e.svc, identity: identity})
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c := harnessv1connect.NewAutomationServiceClient(http.DefaultClient, srv.URL)
	ctx := context.Background()

	created, err := c.CreateAutomation(ctx, connect.NewRequest(&harnessv1.CreateAutomationRequest{Automation: webhookAuto("alerts")}))
	if err != nil || !strings.HasPrefix(created.Msg.WebhookSecret, "whsec_") || created.Msg.Automation.GetWebhook().GetUrl() == "" {
		t.Fatalf("create webhook: %v %v", created, err)
	}
	cron, err := c.CreateAutomation(ctx, connect.NewRequest(&harnessv1.CreateAutomationRequest{Automation: schedule24("daily", "0 9 * * *", "UTC")}))
	if err != nil || cron.Msg.WebhookSecret != "" {
		t.Fatalf("create schedule: %v %v", cron, err)
	}
	id := created.Msg.Automation.Id
	got, err := c.GetAutomation(ctx, connect.NewRequest(&harnessv1.GetAutomationRequest{AutomationId: id}))
	if err != nil || strings.Contains(got.Msg.String(), created.Msg.WebhookSecret) {
		t.Fatalf("get: %v %v", got, err)
	}
	rotated, err := c.RotateWebhookSecret(ctx, connect.NewRequest(&harnessv1.RotateWebhookSecretRequest{AutomationId: id}))
	if err != nil || rotated.Msg.Secret == "" || rotated.Msg.Secret == created.Msg.WebhookSecret {
		t.Fatalf("rotate: %v %v", rotated, err)
	}
	test, err := c.TestAutomation(ctx, connect.NewRequest(&harnessv1.TestAutomationRequest{AutomationId: id, SamplePayload: mustPB(t, map[string]any{"commonLabels": map[string]any{"alertname": "Sample"}, "alerts": []any{}})}))
	if err != nil || test.Msg.Run.TriggerDescription != "Test run" {
		t.Fatalf("test: %v %v", test, err)
	}
	e.execute(runOf2(t, e, test.Msg.Run.Id), `{"commonLabels":{"alertname":"Sample"},"alerts":[]}`)
	if sent := e.runner.sent(); len(sent) != 1 || sent[0].Text != "Alert Sample: []" {
		t.Fatalf("sent = %+v", sent)
	}
	runs, err := c.ListAutomationRuns(ctx, connect.NewRequest(&harnessv1.ListAutomationRunsRequest{AutomationId: id}))
	if err != nil || len(runs.Msg.Runs) != 1 {
		t.Fatalf("runs: %v %v", runs, err)
	}
	paused, err := c.PauseAutomation(ctx, connect.NewRequest(&harnessv1.PauseAutomationRequest{AutomationId: id, Paused: true}))
	if err != nil || !paused.Msg.Automation.Paused {
		t.Fatalf("pause: %v %v", paused, err)
	}
	list, err := c.ListAutomations(ctx, connect.NewRequest(&harnessv1.ListAutomationsRequest{}))
	if err != nil || len(list.Msg.Automations) != 2 {
		t.Fatalf("list: %v %v", list, err)
	}

	caller = bob
	if _, err := c.GetAutomation(ctx, connect.NewRequest(&harnessv1.GetAutomationRequest{AutomationId: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("bob get: %v", err)
	}
	if _, err := c.DeleteAutomation(ctx, connect.NewRequest(&harnessv1.DeleteAutomationRequest{AutomationId: id})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("bob delete: %v", err)
	}
	chatAgent := schedule24("x", "0 9 * * *", "UTC")
	chatAgent.Target = &harnessv1.AgentTarget{Name: generic.DefaultAgent.Name}
	if _, err := c.CreateAutomation(ctx, connect.NewRequest(&harnessv1.CreateAutomationRequest{Automation: chatAgent})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("generic target: %v", err)
	}
	if _, err := c.GetAutomation(ctx, connect.NewRequest(&harnessv1.GetAutomationRequest{AutomationId: "nope"})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad id: %v", err)
	}
	caller = alice
	if _, err := c.DeleteAutomation(ctx, connect.NewRequest(&harnessv1.DeleteAutomationRequest{AutomationId: id})); err != nil {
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
