// Package generic serves model chats through the generic chat agent (T16): it lists the allowlisted models and
// MCP servers, and sends each model-chat turn to the agent as an A2A message whose metadata names the model, the
// MCP servers and the system prompt. The agent's contract is agents/generic/README.md.
package generic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
)

// MetadataKey is the A2A message metadata key the agent reads its per-turn config from.
const MetadataKey = "harness.mirceanton.com/chat-config"

// ErrAutomationTarget is returned for the generic agent as an automation target.
var ErrAutomationTarget = errors.New("the generic chat agent cannot be an automation target")

// Runner starts agent turns (a2a.Tracker implements it).
type Runner interface {
	Send(ctx context.Context, turn a2a.Turn) (*a2a.Run, error)
}

// Generic is the T17 module. It is an app.Module (it only loads configuration), the chats ModelChatSender, and the
// catalog's model and MCP server lists.
type Generic struct {
	runner func() Runner

	mu  sync.RWMutex
	cfg Config
}

// New creates the module. runner is resolved per send because the a2a module may be disabled.
func New(runner func() Runner) *Generic {
	return &Generic{runner: runner, cfg: Config{Agent: DefaultAgent}}
}

// NewWithConfig is New for tests and embedding: the configuration is given instead of read from the environment.
func NewWithConfig(runner func() Runner, cfg Config) *Generic {
	g := New(runner)
	g.cfg = cfg
	return g
}

func (*Generic) Name() string { return "generic-chat" }

func (g *Generic) Register(_ context.Context, d app.Deps, _ *app.Registry) error {
	if d.Mode != "api" {
		return nil
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	g.mu.Lock()
	g.cfg = cfg
	g.mu.Unlock()
	if len(cfg.Models) == 0 {
		d.Logger.Warn("model chats are off: HARNESS_GENERIC_MODELS is empty")
	}
	return nil
}

func (g *Generic) config() Config {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.cfg
}

// Models implements catalog.Pickers.
func (g *Generic) Models(context.Context) []*harnessv1.Model {
	var out []*harnessv1.Model
	for _, o := range g.config().Models {
		out = append(out, &harnessv1.Model{Id: o.ID, DisplayName: o.Name, Description: o.Description})
	}
	return out
}

// McpServers implements catalog.Pickers.
func (g *Generic) McpServers(context.Context) []*harnessv1.McpServer {
	var out []*harnessv1.McpServer
	for _, o := range g.config().MCPServers {
		out = append(out, &harnessv1.McpServer{Id: o.ID, Name: o.Name, Description: o.Description, CredentialMode: o.CredentialMode})
	}
	return out
}

// ValidateModelTarget refuses a model or MCP server outside the allowlist (chats calls it when a target is
// chosen and again before every send).
func (g *Generic) ValidateModelTarget(model string, servers []string) error {
	cfg := g.config()
	if !slices.ContainsFunc(cfg.Models, func(o Option) bool { return o.ID == model }) {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("model %q is not available", model))
	}
	for _, s := range servers {
		if !slices.ContainsFunc(cfg.MCPServers, func(o Option) bool { return o.ID == s }) {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("MCP server %q is not available", s))
		}
	}
	return nil
}

// SendModelTurn implements chats.ModelChatSender. The current model and MCP servers of the chat travel with every
// turn, so changing them between turns needs no other state; the conversation stays in one A2A context. The
// user's token is the request's bearer; the agent exchanges it (S5).
func (g *Generic) SendModelTurn(ctx context.Context, t chats.ModelTurn) error {
	if err := g.ValidateModelTarget(t.Model, t.MCPServers); err != nil {
		return err
	}
	var runner Runner
	if g.runner != nil {
		runner = g.runner()
	}
	if runner == nil {
		return errors.New("generic: agents are not available")
	}
	cfg := g.config()
	_, err := runner.Send(ctx, a2a.Turn{
		Owner: t.Owner, Thread: t.Thread, Agent: cfg.Agent, Model: true,
		Text: t.Text, Token: t.Token, Files: t.Files,
		Metadata: map[string]any{MetadataKey: turnConfig(cfg, t)},
	})
	return err
}

func turnConfig(cfg Config, t chats.ModelTurn) map[string]any {
	servers := t.MCPServers
	if servers == nil {
		servers = []string{}
	}
	c := map[string]any{"model": t.Model, "mcpServers": servers}
	if cfg.SystemPrompt != "" {
		c["systemPrompt"] = cfg.SystemPrompt
	}
	return c
}

// IsAgent reports whether namespace/name is the generic agent.
func (g *Generic) IsAgent(namespace, name string) bool {
	a := g.config().Agent
	return a.Namespace == namespace && a.Name == name
}

// CheckAutomationTarget is for T22's automation validator: it returns ErrAutomationTarget for the generic agent.
// namespace may be empty when the caller only has the catalog name, which is then compared with the agent's name.
func (g *Generic) CheckAutomationTarget(namespace, name string) error {
	a := g.config().Agent
	if name == a.Name && (namespace == "" || namespace == a.Namespace) {
		return ErrAutomationTarget
	}
	return nil
}
