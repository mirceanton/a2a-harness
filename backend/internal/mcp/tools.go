package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/auth"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// errUnavailable marks a disabled or not-yet-ready collaborator; the message reaches the caller as a tool error.
func errUnavailable(message string) error { return errors.New(message) }

// caller resolves the identity the middleware injected; every tool runs as this user.
func caller(ctx context.Context) (auth.User, error) {
	user, ok := auth.FromContext(ctx)
	if !ok {
		return auth.User{}, errors.New("no authenticated caller")
	}
	return user, nil
}

// automationWho is the caller as the automations service expects it, with the request's token for gateway calls.
func automationWho(ctx context.Context) (automations.Identity, error) {
	user, err := caller(ctx)
	if err != nil {
		return automations.Identity{}, err
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return automations.Identity{}, err
	}
	return automations.Identity{UserID: id, IsAdmin: user.IsAdmin, Token: func() (string, error) { return auth.AccessToken(ctx) }}, nil
}

// protoOutput renders a proto message as the structured JSON content of a tool result, in the same shape the
// Connect API serves (protojson: camelCase, enum names).
func protoOutput(msg proto.Message) (map[string]any, error) {
	raw, err := protojson.Marshal(msg)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- introspection --------------------------------------------------------------------------------------------

func registerReadTools(server *mcp.Server, t *toolset) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_models",
		Description: "List the allowlisted models a chat or a new agent may use, with their gateway route. An agent's model_id must be one of these ids.",
		Annotations: readOnly(),
	}, t.listModels)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_agents",
		Description: "List every agent and team in the catalog (teams first): name, kind, description, model, tools, members and status, plus any open app change (PR) for it. Use it to find which agent fits a task.",
		Annotations: readOnly(),
	}, t.listAgents)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_mcp_servers",
		Description: "List MCP servers and their tools. By default the full cluster catalog for building agents (server ids, tools, credential mode); with for_model_chat=true the subset a model chat may use. An agent binds a server by listing its exact tool_names; a server with no tools listed is not used.",
		Annotations: readOnly(),
	}, t.listMcpServers)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_my_access",
		Description: "List what the calling user may use — models, MCP servers, agents and teams — evaluated from the same gateway policies the gateway enforces, with the roles that grant each item and the user's roles. Optionally filter by kind: model, mcp_server or agent.",
		Annotations: readOnly(),
	}, t.getMyAccess)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_usage",
		Description: "The calling user's token usage and cost: totals for the last days (default 30), split by model, agent, client and source (chats, automations, other clients). include_activity adds the day-by-day grid of the current year.",
		Annotations: readOnly(),
	}, t.getUsage)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_docs",
		Description: "Search the platform knowledge base: how agents, teams, automations, credentials, models and the GitOps change flow work. Returns the most relevant sections. Use it before guessing how a feature works.",
		Annotations: readOnly(),
	}, t.searchDocs)
}

func (t *toolset) listModels(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, map[string]any, error) {
	if _, err := caller(ctx); err != nil {
		return nil, nil, err
	}
	if t.svc.pickers == nil {
		return nil, nil, errUnavailable("model chats are not configured")
	}
	out, err := protoOutput(&harnessv1.ListModelsResponse{Models: t.svc.pickers.Models(ctx)})
	return nil, out, err
}

type listAgentsInput struct {
	// No paging: the catalog is small and an assistant wants the whole picture.
}

func (t *toolset) listAgents(ctx context.Context, _ *mcp.CallToolRequest, _ listAgentsInput) (*mcp.CallToolResult, map[string]any, error) {
	if _, err := caller(ctx); err != nil {
		return nil, nil, err
	}
	if t.svc.catalog == nil {
		return nil, nil, errUnavailable("the agent catalog is not configured")
	}
	cat := t.svc.catalog()
	if cat == nil {
		return nil, nil, errUnavailable("the agent catalog is not available (no cluster access)")
	}
	entries, err := cat.List(ctx, auth.AccessToken)
	if err != nil {
		return nil, nil, fmt.Errorf("the agent catalog is temporarily unavailable: %w", err)
	}
	list := make([]*harnessv1.Agent, 0, len(entries))
	for _, e := range entries {
		list = append(list, e.Proto())
	}
	if t.svc.agents != nil {
		if s := t.svc.agents(); s != nil {
			if overlaid, err := s.Overlay(ctx, list); err == nil {
				list = overlaid
			}
		}
	}
	out, err := protoOutput(&harnessv1.ListAgentsResponse{Agents: list})
	return nil, out, err
}

type listMcpServersInput struct {
	ForModelChat bool `json:"for_model_chat,omitempty" jsonschema:"true lists only the servers a model chat may use; default false lists the full cluster catalog with tools for building agents"`
}

func (t *toolset) listMcpServers(ctx context.Context, _ *mcp.CallToolRequest, in listMcpServersInput) (*mcp.CallToolResult, map[string]any, error) {
	if _, err := caller(ctx); err != nil {
		return nil, nil, err
	}
	if in.ForModelChat {
		if t.svc.pickers == nil {
			return nil, nil, errUnavailable("model chats are not configured")
		}
		out, err := protoOutput(&harnessv1.ListMcpServersResponse{Servers: t.svc.pickers.McpServers(ctx)})
		return nil, out, err
	}
	s, err := t.requireAgentService()
	if err != nil {
		return nil, nil, err
	}
	servers, err := s.McpCatalog(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("the MCP catalog is temporarily unavailable: %w", err)
	}
	out, err := protoOutput(&harnessv1.ListMcpServersResponse{Servers: servers})
	return nil, out, err
}

type getMyAccessInput struct {
	Kind string `json:"kind,omitempty" jsonschema:"optional filter: model, mcp_server or agent; default returns every kind"`
}

func (t *toolset) getMyAccess(ctx context.Context, _ *mcp.CallToolRequest, in getMyAccessInput) (*mcp.CallToolResult, map[string]any, error) {
	if _, err := caller(ctx); err != nil {
		return nil, nil, err
	}
	if t.svc.access == nil {
		return nil, nil, errUnavailable("access evaluation is not configured")
	}
	s := t.svc.access()
	if s == nil {
		return nil, nil, errUnavailable("access evaluation is not available (no cluster access)")
	}
	req := &harnessv1.ListAccessRequest{PageSize: 500}
	switch in.Kind {
	case "":
	case "model":
		req.Kind = harnessv1.AccessKind_ACCESS_KIND_MODEL
	case "mcp_server":
		req.Kind = harnessv1.AccessKind_ACCESS_KIND_MCP_SERVER
	case "agent":
		req.Kind = harnessv1.AccessKind_ACCESS_KIND_AGENT
	default:
		return nil, nil, fmt.Errorf("kind must be model, mcp_server or agent, not %q", in.Kind)
	}
	resp, err := s.ListAccess(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	out, err := protoOutput(resp)
	return nil, out, err
}

type getUsageInput struct {
	Days            int  `json:"days,omitempty" jsonschema:"window in days ending now, 1 to 365; default 30"`
	IncludeActivity bool `json:"include_activity,omitempty" jsonschema:"include the day-by-day activity grid of the current year (large)"`
}

func (t *toolset) getUsage(ctx context.Context, _ *mcp.CallToolRequest, in getUsageInput) (*mcp.CallToolResult, map[string]any, error) {
	user, err := caller(ctx)
	if err != nil {
		return nil, nil, err
	}
	if t.svc.usage == nil {
		return nil, nil, errUnavailable("usage reporting is not configured")
	}
	s := t.svc.usage()
	if s == nil {
		return nil, nil, errUnavailable("usage reporting is not configured (no ClickHouse)")
	}
	days := in.Days
	if days == 0 {
		days = 30
	}
	if days < 1 || days > 365 {
		return nil, nil, errors.New("days must be between 1 and 365")
	}
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	resp, err := s.Get(ctx, id, user.Subject, &harnessv1.GetUsageRequest{
		StartTime:    timestamppb.New(now.AddDate(0, 0, -days)),
		EndTime:      timestamppb.New(now),
		ActivityYear: int32(now.Year()),
	})
	if err != nil {
		return nil, nil, err
	}
	if !in.IncludeActivity {
		resp.Activity = nil
	}
	out, err := protoOutput(resp)
	return nil, out, err
}
