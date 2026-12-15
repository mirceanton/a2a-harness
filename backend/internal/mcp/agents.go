package mcp

import (
	"context"
	"fmt"
	"strings"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---- input shapes ----------------------------------------------------------------------------------------------
//
// The inputs mirror AgentChangeSpec/AgentDefinition (proto/harness/v1/agent.proto) with lower-case words for the
// enums, so an assistant can fill them from list_models, list_mcp_servers and get_agent_definition output.

type toolSelectionInput struct {
	ServerID          string   `json:"server_id" jsonschema:"MCP server id from list_mcp_servers"`
	ToolNames         []string `json:"tool_names" jsonschema:"the exact tools to enable on this server; a server with no tools listed is not bound. List every tool to enable the whole server"`
	ApprovalToolNames []string `json:"approval_tool_names,omitempty" jsonschema:"subset of tool_names that pauses for human approval before running; each must appear in tool_names"`
}

type agentDefinitionInput struct {
	Name                 string               `json:"name" jsonschema:"DNS-style identifier, lower-case letters, digits and hyphens; the catalog name"`
	Kind                 string               `json:"kind" jsonschema:"agent or team"`
	Description          string               `json:"description,omitempty" jsonschema:"short user-facing description shown in the picker"`
	IconURL              string               `json:"icon_url,omitempty" jsonschema:"optional icon URL"`
	ModelID              string               `json:"model_id,omitempty" jsonschema:"model id from list_models; empty takes the deployment default. Teams usually leave it empty and delegate to members"`
	Instructions         string               `json:"instructions,omitempty" jsonschema:"the system prompt: role, behaviour and limits of the agent"`
	Tools                []toolSelectionInput `json:"tools,omitempty" jsonschema:"MCP servers and the exact tools the agent may call"`
	CredentialReferences []string             `json:"credential_references,omitempty" jsonschema:"Git credential references from list_credential_references the agent may use"`
	MemberNames          []string             `json:"member_names,omitempty" jsonschema:"teams only: the agent names that make up the team"`
	TeamStrategy         string               `json:"team_strategy,omitempty" jsonschema:"teams only: parallel (default) or sequential"`
}

type agentChangeInput struct {
	Operation  string                `json:"operation" jsonschema:"create, edit or delete. Anyone may create; edit and delete need an administrator and an app-managed agent"`
	Definition *agentDefinitionInput `json:"definition" jsonschema:"the desired definition; for delete only name and kind are read"`
}

func (in agentChangeInput) toProto() (*harnessv1.AgentChangeSpec, error) {
	var op harnessv1.ChangeOperation
	switch strings.ToLower(in.Operation) {
	case "create":
		op = harnessv1.ChangeOperation_CHANGE_OPERATION_CREATE
	case "edit":
		op = harnessv1.ChangeOperation_CHANGE_OPERATION_EDIT
	case "delete":
		op = harnessv1.ChangeOperation_CHANGE_OPERATION_DELETE
	default:
		return nil, fmt.Errorf("operation must be create, edit or delete, not %q", in.Operation)
	}
	if in.Definition == nil {
		return nil, fmt.Errorf("definition is required")
	}
	d := in.Definition
	var kind harnessv1.AgentKind
	switch strings.ToLower(d.Kind) {
	case "agent":
		kind = harnessv1.AgentKind_AGENT_KIND_AGENT
	case "team":
		kind = harnessv1.AgentKind_AGENT_KIND_TEAM
	default:
		return nil, fmt.Errorf("kind must be agent or team, not %q", d.Kind)
	}
	def := &harnessv1.AgentDefinition{
		Name: d.Name, Kind: kind, Description: d.Description, IconUrl: d.IconURL, ModelId: d.ModelID,
		Instructions: d.Instructions, CredentialReferences: d.CredentialReferences, MemberNames: d.MemberNames,
	}
	for _, sel := range d.Tools {
		def.Tools = append(def.Tools, &harnessv1.ToolSelection{
			ServerId: sel.ServerID, ToolNames: sel.ToolNames, ApprovalToolNames: sel.ApprovalToolNames,
		})
	}
	switch strings.ToLower(d.TeamStrategy) {
	case "", "parallel":
		def.TeamStrategy = harnessv1.TeamStrategy_TEAM_STRATEGY_PARALLEL
	case "sequential":
		def.TeamStrategy = harnessv1.TeamStrategy_TEAM_STRATEGY_SEQUENTIAL
	default:
		return nil, fmt.Errorf("team_strategy must be parallel or sequential, not %q", d.TeamStrategy)
	}
	return &harnessv1.AgentChangeSpec{Operation: op, Definition: def}, nil
}

// ---- tools -----------------------------------------------------------------------------------------------------

func registerAgentTools(server *mcp.Server, t *toolset) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_agent_definition",
		Description: "Read an agent or team's definition as it is in Git: instructions, model, tools, members, credential references. Prefills an edit; app_managed tells whether the app may change it.",
		Annotations: readOnly(),
	}, t.getAgentDefinition)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_credential_references",
		Description: "List the credential references (Secret names in Git) an agent may reference. References only, never secret values.",
		Annotations: readOnly(),
	}, t.listCredentialReferences)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "preview_agent_change",
		Description: "Render and check an agent or team change without opening a PR: returns the exact Git files, validation messages (ERROR blocks opening) and a preview_token. Always preview first, show the user the files and findings, and only then open.",
		Annotations: readOnly(),
	}, t.previewAgentChange)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "open_agent_change",
		Description: "Open the pull request for a change that was previewed: pass the identical change and the preview_token from preview_agent_change. An administrator reviews and merges the PR; Flux then rolls the agent out. Returns the change id and PR URL to report to the user.",
		Annotations: additive(),
	}, t.openAgentChange)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_agent_change",
		Description: "Track an opened change: state pr_open (awaiting merge), merged (Flux rolling out), ready, failed, or closed, with the PR URL and the live agent's conditions.",
		Annotations: readOnly(),
	}, t.getAgentChange)
}

type getAgentDefinitionInput struct {
	Name string `json:"name" jsonschema:"agent or team name from list_agents"`
}

func (t *toolset) getAgentDefinition(ctx context.Context, _ *mcp.CallToolRequest, in getAgentDefinitionInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.GetAgentDefinition(ctx, &harnessv1.GetAgentDefinitionRequest{Name: in.Name})
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}

func (t *toolset) listCredentialReferences(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.ListCredentialReferences(ctx, &harnessv1.ListCredentialReferencesRequest{})
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}

type previewAgentChangeInput struct {
	Change agentChangeInput `json:"change" jsonschema:"the change to render and check"`
}

func (t *toolset) previewAgentChange(ctx context.Context, _ *mcp.CallToolRequest, in previewAgentChangeInput) (*mcp.CallToolResult, map[string]any, error) {
	spec, err := in.Change.toProto()
	if err != nil {
		return nil, nil, err
	}
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.PreviewAgentChange(ctx, &harnessv1.PreviewAgentChangeRequest{Change: spec})
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}

type openAgentChangeInput struct {
	Change       agentChangeInput `json:"change" jsonschema:"the identical change that was previewed"`
	PreviewToken string           `json:"preview_token" jsonschema:"the preview_token returned by preview_agent_change for this exact change"`
}

func (t *toolset) openAgentChange(ctx context.Context, _ *mcp.CallToolRequest, in openAgentChangeInput) (*mcp.CallToolResult, map[string]any, error) {
	spec, err := in.Change.toProto()
	if err != nil {
		return nil, nil, err
	}
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.OpenAgentChange(ctx, &harnessv1.OpenAgentChangeRequest{Change: spec, PreviewToken: in.PreviewToken})
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}

type getAgentChangeInput struct {
	ChangeID string `json:"change_id" jsonschema:"the change id returned by open_agent_change"`
}

func (t *toolset) getAgentChange(ctx context.Context, _ *mcp.CallToolRequest, in getAgentChangeInput) (*mcp.CallToolResult, map[string]any, error) {
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	resp, err := s.GetAgentChange(ctx, &harnessv1.GetAgentChangeRequest{ChangeId: in.ChangeID})
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}
