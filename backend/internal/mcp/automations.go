package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---- input shapes ----------------------------------------------------------------------------------------------

type scheduleInput struct {
	Cron     string `json:"cron" jsonschema:"5-field cron expression, e.g. 0 7 * * 1-5 for weekdays at 07:00; @every is not supported"`
	TimeZone string `json:"time_zone,omitempty" jsonschema:"IANA time zone, e.g. Europe/Bucharest; default UTC"`
}

type automationTargetInput struct {
	Name string `json:"name" jsonschema:"an existing agent or team name from list_agents; models and the generic chat agent are not valid targets"`
	Kind string `json:"kind,omitempty" jsonschema:"agent or team; resolved from the catalog when omitted"`
}

type automationInput struct {
	ID                          string                `json:"id,omitempty" jsonschema:"update only: the automation id"`
	Name                        string                `json:"name" jsonschema:"display name, at most 120 characters"`
	Schedule                    *scheduleInput        `json:"schedule,omitempty" jsonschema:"cron trigger; exactly one of schedule or webhook"`
	Webhook                     bool                  `json:"webhook,omitempty" jsonschema:"true creates a webhook trigger with a signed URL; the secret is shown only on create and rotate"`
	Target                      automationTargetInput `json:"target" jsonschema:"the agent or team that runs"`
	PromptTemplate              string                `json:"prompt_template" jsonschema:"Go text/template rendered with the trigger payload: {{ .field }}, {{ json . }}, upper, lower, trim, join, truncate, default. For schedules the payload is the cron fire data"`
	Policy                      string                `json:"policy,omitempty" jsonschema:"read_only (default: tool calls that would pause are refused), approval_required (pauses for the owner) or auto_approve (approves tool calls automatically; ask_user pauses cancel the run)"`
	NotifyOnlyApprovalOrFailure bool                  `json:"notify_only_approval_or_failure,omitempty" jsonschema:"notify only when a run needs approval or fails"`
	Continuity                  bool                  `json:"continuity,omitempty" jsonschema:"include the previous run's summary in a fresh context"`
	Paused                      bool                  `json:"paused,omitempty" jsonschema:"create paused"`
}

func (in automationInput) toProto() (*harnessv1.Automation, error) {
	a := &harnessv1.Automation{
		Id: in.ID, Name: in.Name, PromptTemplate: in.PromptTemplate,
		NotifyOnlyApprovalOrFailure: in.NotifyOnlyApprovalOrFailure, Continuity: in.Continuity, Paused: in.Paused,
	}
	switch {
	case in.Schedule != nil && in.Webhook:
		return nil, errors.New("choose one trigger: schedule or webhook, not both")
	case in.Schedule != nil:
		a.Trigger = &harnessv1.Automation_Schedule{Schedule: &harnessv1.ScheduleTrigger{Cron: in.Schedule.Cron, TimeZone: in.Schedule.TimeZone}}
	case in.Webhook:
		a.Trigger = &harnessv1.Automation_Webhook{Webhook: &harnessv1.WebhookTrigger{}}
	default:
		return nil, errors.New("a schedule or webhook trigger is required")
	}
	switch strings.ToLower(in.Policy) {
	case "", "read_only":
		a.Policy = harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY
	case "approval_required":
		a.Policy = harnessv1.AutomationPolicy_AUTOMATION_POLICY_APPROVAL_REQUIRED
	case "auto_approve":
		a.Policy = harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE
	default:
		return nil, fmt.Errorf("policy must be read_only, approval_required or auto_approve, not %q", in.Policy)
	}
	kind := harnessv1.AgentKind_AGENT_KIND_AGENT
	switch strings.ToLower(in.Target.Kind) {
	case "", "agent":
	case "team":
		kind = harnessv1.AgentKind_AGENT_KIND_TEAM
	default:
		return nil, fmt.Errorf("target.kind must be agent or team, not %q", in.Target.Kind)
	}
	a.Target = &harnessv1.AgentTarget{Name: in.Target.Name, Kind: kind}
	return a, nil
}

// automationFail maps the service's domain errors to caller-facing messages, as the RPC layer does; unexpected
// errors are logged and hidden.
func (t *toolset) automationFail(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, automations.ErrNotFound):
		return errors.New("automation not found; it must exist and be owned by the calling user")
	case errors.Is(err, automations.ErrInvalid), errors.Is(err, automations.ErrUnavailable):
		return err
	}
	if t.log != nil {
		t.log.Error("mcp: automation request failed", "error", err)
	}
	return errors.New("automation request failed")
}

func automationID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, errors.New("automation_id must be a UUID")
	}
	return id, nil
}

// pageLimit normalises a page size as the RPC layer does: default 50, at most 200.
func pageLimit(limit int32) int32 {
	if limit <= 0 {
		return 50
	}
	return min(limit, 200)
}

// ---- tools -----------------------------------------------------------------------------------------------------

func registerAutomationTools(server *mcp.Server, t *toolset) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_automations",
		Description: "List the calling user's automations, newest first, each with its trigger, target, policy and last run.",
		Annotations: readOnly(),
	}, t.listAutomations)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_automation",
		Description: "Read one of the calling user's automations, including its last run.",
		Annotations: readOnly(),
	}, t.getAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "create_automation",
		Description: "Create an automation owned by the calling user: a cron schedule or a webhook, an existing agent or team target, a prompt template and an approval policy. Webhook automations return their signing secret exactly once — hand it to the user. Runs are metered against the owner like chats.",
		Annotations: additive(),
	}, t.createAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "update_automation",
		Description: "Replace the definition of an owned automation (id required). The trigger type is fixed at creation: a schedule stays a schedule, a webhook stays a webhook.",
		Annotations: destructive(),
	}, t.updateAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "delete_automation",
		Description: "Delete an owned automation and its runs.",
		Annotations: destructive(),
	}, t.deleteAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "pause_automation",
		Description: "Pause or resume an owned automation. Paused schedules do not fire; webhooks answer 409.",
		Annotations: destructive(),
	}, t.pauseAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "test_automation",
		Description: "Start one run of an owned automation now, with an optional sample JSON payload for the prompt template. Returns the run; poll list_automation_runs for its outcome.",
		Annotations: additive(),
	}, t.testAutomation)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_automation_runs",
		Description: "List an owned automation's runs, newest first: state, trigger description, title, error and timestamps.",
		Annotations: readOnly(),
	}, t.listAutomationRuns)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "rotate_webhook_secret",
		Description: "Rotate an owned webhook automation's signing secret. The new secret is returned exactly once; the old one stops working. Give it to the user.",
		Annotations: destructive(),
	}, t.rotateWebhookSecret)
}

type listAutomationsInput struct {
	Limit  int32 `json:"limit,omitempty" jsonschema:"page size, default 50, max 200"`
	Offset int32 `json:"offset,omitempty" jsonschema:"number of automations to skip"`
}

func (t *toolset) listAutomations(ctx context.Context, _ *mcp.CallToolRequest, in listAutomationsInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	list, err := s.List(ctx, who, pageLimit(in.Limit), max(in.Offset, 0))
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.ListAutomationsResponse{Automations: list})
	return nil, out, err
}

type getAutomationInput struct {
	AutomationID string `json:"automation_id" jsonschema:"the automation id from list_automations"`
}

func (t *toolset) getAutomation(ctx context.Context, _ *mcp.CallToolRequest, in getAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.Get(ctx, who, id)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.GetAutomationResponse{Automation: a})
	return nil, out, err
}

type createAutomationInput struct {
	Automation automationInput `json:"automation" jsonschema:"the automation to create"`
}

func (t *toolset) createAutomation(ctx context.Context, _ *mcp.CallToolRequest, in createAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	a, err := in.Automation.toProto()
	if err != nil {
		return nil, nil, err
	}
	created, secret, err := s.Create(ctx, who, a)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.CreateAutomationResponse{Automation: created, WebhookSecret: secret})
	return nil, out, err
}

type updateAutomationInput struct {
	Automation automationInput `json:"automation" jsonschema:"the full replacement definition, with id"`
}

func (t *toolset) updateAutomation(ctx context.Context, _ *mcp.CallToolRequest, in updateAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	if in.Automation.ID == "" {
		return nil, nil, errors.New("automation.id is required for update")
	}
	a, err := in.Automation.toProto()
	if err != nil {
		return nil, nil, err
	}
	updated, err := s.Update(ctx, who, a)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.UpdateAutomationResponse{Automation: updated})
	return nil, out, err
}

type deleteAutomationInput struct {
	AutomationID string `json:"automation_id" jsonschema:"the automation to delete"`
}

func (t *toolset) deleteAutomation(ctx context.Context, _ *mcp.CallToolRequest, in deleteAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.Delete(ctx, who, id); err != nil {
		return nil, nil, t.automationFail(err)
	}
	return nil, map[string]any{"deleted": true}, nil
}

type pauseAutomationInput struct {
	AutomationID string `json:"automation_id" jsonschema:"the automation to pause or resume"`
	Paused       bool   `json:"paused" jsonschema:"true pauses, false resumes"`
}

func (t *toolset) pauseAutomation(ctx context.Context, _ *mcp.CallToolRequest, in pauseAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.Pause(ctx, who, id, in.Paused)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.PauseAutomationResponse{Automation: a})
	return nil, out, err
}

type testAutomationInput struct {
	AutomationID  string         `json:"automation_id" jsonschema:"the automation to run once"`
	SamplePayload map[string]any `json:"sample_payload,omitempty" jsonschema:"optional JSON object the prompt template renders with"`
}

func (t *toolset) testAutomation(ctx context.Context, _ *mcp.CallToolRequest, in testAutomationInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	var sample []byte
	if in.SamplePayload != nil {
		if sample, err = json.Marshal(in.SamplePayload); err != nil {
			return nil, nil, fmt.Errorf("sample_payload is not JSON: %w", err)
		}
	}
	run, err := s.Test(ctx, who, id, sample)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.TestAutomationResponse{Run: run})
	return nil, out, err
}

type listAutomationRunsInput struct {
	AutomationID string `json:"automation_id" jsonschema:"the automation whose runs to list"`
	Limit        int32  `json:"limit,omitempty" jsonschema:"page size, default 50, max 200"`
	Offset       int32  `json:"offset,omitempty" jsonschema:"number of runs to skip"`
}

func (t *toolset) listAutomationRuns(ctx context.Context, _ *mcp.CallToolRequest, in listAutomationRunsInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	runs, err := s.ListRuns(ctx, who, id, pageLimit(in.Limit), max(in.Offset, 0), []string{}, pgtype.Timestamptz{})
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.ListAutomationRunsResponse{Runs: runs})
	return nil, out, err
}

type rotateWebhookSecretInput struct {
	AutomationID string `json:"automation_id" jsonschema:"the webhook automation whose secret to rotate"`
}

func (t *toolset) rotateWebhookSecret(ctx context.Context, _ *mcp.CallToolRequest, in rotateWebhookSecretInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAutomations()
	if err != nil {
		return nil, nil, err
	}
	who, err := automationWho(ctx)
	if err != nil {
		return nil, nil, err
	}
	id, err := automationID(in.AutomationID)
	if err != nil {
		return nil, nil, err
	}
	secret, err := s.RotateSecret(ctx, who, id)
	if err != nil {
		return nil, nil, t.automationFail(err)
	}
	out, err := protoOutput(&harnessv1.RotateWebhookSecretResponse{Secret: secret})
	return nil, out, err
}
