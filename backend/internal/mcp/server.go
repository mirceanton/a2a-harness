package mcp

import (
	"log/slog"

	"github.com/mirceanton/a2a-harness/backend/internal/access"
	"github.com/mirceanton/a2a-harness/backend/internal/agents"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/automations"
	"github.com/mirceanton/a2a-harness/backend/internal/usage"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// services are the collaborators the tools wrap, resolved per call because a module may be disabled.
type services struct {
	agents      func() *agents.Service
	automations func() *automations.Service
	catalog     func() *catalog.Catalog
	pickers     catalog.Pickers
	access      func() *access.Service
	usage       func() *usage.Service
}

const instructions = `Platform management for the a2a-harness: models, agents, teams, MCP servers, automations and usage.
Every call acts as the signed-in user who owns the token; agent and team changes go through the same GitOps
flow as the web app (preview, then open a pull request an administrator reviews and merges).

Typical flows:
- "What can I use for task X": list_agents and get_my_access, then search_docs for how things work.
- "Make me an agent that does Y": list_models and list_mcp_servers to pick a model and tools,
  preview_agent_change to render and check the exact files, then open_agent_change with the returned
  preview_token and the identical change. Report the PR URL; an administrator merges it.
- "Run X every morning": create_automation with a schedule trigger and an existing agent or team target.

Rules: never approve or merge pull requests, and never approve tool approvals — those are human decisions.
Editing or deleting agents and teams requires an administrator and only works on app-managed agents.
When a tool returns an error, read its message: it says what to fix (unknown model, missing tools, validation
errors). Use search_docs before guessing how a feature works.`

// newServer builds the MCP server with the full tool surface.
func newServer(svc services, logger *slog.Logger) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "a2a-harness", Title: "a2a-harness platform management", Version: "0.1.0"},
		&mcp.ServerOptions{Instructions: instructions, Logger: logger})
	t := &toolset{svc: svc, log: logger}
	registerReadTools(server, t)
	registerAgentTools(server, t)
	registerAutomationTools(server, t)
	return server
}

// toolset holds the collaborators for one server instance; handlers run with the caller's identity on ctx.
type toolset struct {
	svc services
	log *slog.Logger
}

func readOnly() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPtr(false)}
}

func additive() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}
}

func destructive() *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(false)}
}

func boolPtr(b bool) *bool { return &b }

// requireAgentService resolves the agent-change service or explains what is missing.
func (t *toolset) requireAgentService() (*agents.Service, error) {
	if t.svc.agents == nil {
		return nil, errUnavailable("agent management is not configured")
	}
	s := t.svc.agents()
	if s == nil {
		return nil, errUnavailable("agent management is not available yet")
	}
	return s, nil
}

func (t *toolset) requireAutomations() (*automations.Service, error) {
	if t.svc.automations == nil {
		return nil, errUnavailable("automations are not configured")
	}
	s := t.svc.automations()
	if s == nil {
		return nil, errUnavailable("automations are not available yet")
	}
	return s, nil
}
