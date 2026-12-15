package mcp

import (
	"testing"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

func TestAgentChangeInputToProto(t *testing.T) {
	in := agentChangeInput{
		Operation: "create",
		Definition: &agentDefinitionInput{
			Name: "news-digest", Kind: "agent", Description: "Daily news", ModelID: "claude",
			Instructions: "Summarize the news.",
			Tools: []toolSelectionInput{
				{ServerID: "exa", ToolNames: []string{"exa_search", "exa_fetch"}, ApprovalToolNames: []string{"exa_fetch"}},
			},
			CredentialReferences: []string{"exa-key"},
		},
	}
	spec, err := in.toProto()
	if err != nil {
		t.Fatal(err)
	}
	if spec.GetOperation() != harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE {
		t.Errorf("operation = %v", spec.GetOperation())
	}
	d := spec.GetDefinition()
	if d.GetName() != "news-digest" || d.GetKind() != harnessv1.AgentKind_AGENT_KIND_AGENT || d.GetModelId() != "claude" {
		t.Errorf("definition = %+v", d)
	}
	if len(d.GetTools()) != 1 || d.GetTools()[0].GetServerId() != "exa" || len(d.GetTools()[0].GetToolNames()) != 2 {
		t.Errorf("tools = %+v", d.GetTools())
	}
	if d.GetTeamStrategy() != harnessv1.TeamStrategy_TEAM_STRATEGY_PARALLEL {
		t.Errorf("default strategy = %v", d.GetTeamStrategy())
	}
}

func TestAgentChangeInputTeam(t *testing.T) {
	in := agentChangeInput{Operation: "edit", Definition: &agentDefinitionInput{
		Name: "sre", Kind: "TEAM", MemberNames: []string{"a", "b"}, TeamStrategy: "sequential",
	}}
	spec, err := in.toProto()
	if err != nil {
		t.Fatal(err)
	}
	d := spec.GetDefinition()
	if d.GetKind() != harnessv1.AgentKind_AGENT_KIND_TEAM || d.GetTeamStrategy() != harnessv1.TeamStrategy_TEAM_STRATEGY_SEQUENTIAL {
		t.Errorf("definition = %+v", d)
	}
	if spec.GetOperation() != harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT {
		t.Errorf("operation = %v", spec.GetOperation())
	}
}

func TestAgentChangeInputRefusals(t *testing.T) {
	cases := []struct {
		name string
		in   agentChangeInput
	}{
		{"bad operation", agentChangeInput{Operation: "merge", Definition: &agentDefinitionInput{Name: "x", Kind: "agent"}}},
		{"no definition", agentChangeInput{Operation: "create"}},
		{"bad kind", agentChangeInput{Operation: "create", Definition: &agentDefinitionInput{Name: "x", Kind: "model"}}},
		{"bad strategy", agentChangeInput{Operation: "create", Definition: &agentDefinitionInput{Name: "x", Kind: "team", TeamStrategy: "round-robin"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.in.toProto(); err == nil {
				t.Error("expected a validation error")
			}
		})
	}
}

func TestAutomationInputToProto(t *testing.T) {
	in := automationInput{
		Name: "Morning report", Schedule: &scheduleInput{Cron: "0 7 * * 1-5", TimeZone: "Europe/Bucharest"},
		Target: automationTargetInput{Name: "gitops-fixer"}, PromptTemplate: "Report for {{ .scheduledDate }}",
	}
	a, err := in.toProto()
	if err != nil {
		t.Fatal(err)
	}
	if a.GetSchedule().GetCron() != "0 7 * * 1-5" || a.GetSchedule().GetTimeZone() != "Europe/Bucharest" {
		t.Errorf("trigger = %+v", a.GetTrigger())
	}
	if a.GetPolicy() != harnessv1.AutomationPolicy_AUTOMATION_POLICY_READ_ONLY {
		t.Errorf("default policy = %v", a.GetPolicy())
	}
	if a.GetTarget().GetName() != "gitops-fixer" || a.GetTarget().GetKind() != harnessv1.AgentKind_AGENT_KIND_AGENT {
		t.Errorf("target = %+v", a.GetTarget())
	}
}

func TestAutomationInputWebhookAndPolicies(t *testing.T) {
	in := automationInput{Name: "alerts", Webhook: true, Target: automationTargetInput{Name: "sre-team", Kind: "team"},
		PromptTemplate: "{{ .alerts }}", Policy: "auto_approve"}
	a, err := in.toProto()
	if err != nil {
		t.Fatal(err)
	}
	if a.GetWebhook() == nil {
		t.Error("webhook trigger missing")
	}
	if a.GetPolicy() != harnessv1.AutomationPolicy_AUTOMATION_POLICY_AUTO_APPROVE {
		t.Errorf("policy = %v", a.GetPolicy())
	}
	if a.GetTarget().GetKind() != harnessv1.AgentKind_AGENT_KIND_TEAM {
		t.Errorf("target kind = %v", a.GetTarget().GetKind())
	}
}

func TestAutomationInputRefusals(t *testing.T) {
	base := automationInput{Name: "x", Target: automationTargetInput{Name: "gitops-fixer"}, PromptTemplate: "hi"}
	cases := []struct {
		name string
		mut  func(*automationInput)
	}{
		{"no trigger", func(*automationInput) {}},
		{"both triggers", func(a *automationInput) { a.Schedule = &scheduleInput{Cron: "0 7 * * *"}; a.Webhook = true }},
		{"bad policy", func(a *automationInput) { a.Webhook = true; a.Policy = "yolo" }},
		{"bad target kind", func(a *automationInput) { a.Webhook = true; a.Target.Kind = "model" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.mut(&in)
			if _, err := in.toProto(); err == nil {
				t.Error("expected a validation error")
			}
		})
	}
}
