package generic

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/config"
)

// Option is one model or MCP server on offer. Name defaults to the ID.
type Option struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// CredentialMode (MCP servers only) is "agent" or "user", as declared in Git; the picker can hint at it.
	CredentialMode string `json:"credentialMode,omitempty"`
}

// Config is the harness-side allowlist and the address of the generic agent.
//
// The allowlist is configured here and, separately, on the agent (GENERIC_AGENT_ALLOWED_MODELS and
// GENERIC_AGENT_ALLOWED_MCP_SERVERS). The agent's lists must contain everything listed here, or turns for the
// extra entries fail with model_not_allowed / mcp_server_not_allowed. The backend list is the one users see;
// the agent's is its own guard.
type Config struct {
	Agent        a2a.AgentRef
	Models       []Option
	MCPServers   []Option
	SystemPrompt string // optional; the agent's default applies when empty
}

// DefaultAgent is where the Kagent BYO agent of examples/agentgateway/generic-agent lives.
var DefaultAgent = a2a.AgentRef{Namespace: "ai-agents", Name: "generic-agent"}

// LoadConfig reads HARNESS_GENERIC_* settings (each also accepts a _FILE variant):
//
//	GENERIC_AGENT          namespace/name of the Kagent Agent (default ai-agents/generic-agent)
//	GENERIC_MODELS         allowlisted models: comma-separated IDs, or a JSON array of {id, name, description}
//	GENERIC_MCP_SERVERS    allowlisted MCP servers: same format, plus credentialMode ("agent" or "user")
//	GENERIC_SYSTEM_PROMPT  optional system prompt sent with every turn
//
// Without GENERIC_MODELS model chats are off: the pickers are empty and sends are refused.
func LoadConfig() (Config, error) {
	cfg := Config{Agent: DefaultAgent}
	get := func(name string) (string, error) {
		v, err := config.String(name)
		return strings.TrimSpace(v), err
	}
	agent, err := get("GENERIC_AGENT")
	if err != nil {
		return cfg, err
	}
	if agent != "" {
		ns, name, ok := strings.Cut(agent, "/")
		if !ok || ns == "" || name == "" {
			return cfg, errors.New("HARNESS_GENERIC_AGENT must be namespace/name")
		}
		cfg.Agent = a2a.AgentRef{Namespace: ns, Name: name}
	}
	models, err := get("GENERIC_MODELS")
	if err != nil {
		return cfg, err
	}
	if cfg.Models, err = ParseOptions(models); err != nil {
		return cfg, fmt.Errorf("HARNESS_GENERIC_MODELS: %w", err)
	}
	servers, err := get("GENERIC_MCP_SERVERS")
	if err != nil {
		return cfg, err
	}
	if cfg.MCPServers, err = ParseOptions(servers); err != nil {
		return cfg, fmt.Errorf("HARNESS_GENERIC_MCP_SERVERS: %w", err)
	}
	cfg.SystemPrompt, err = get("GENERIC_SYSTEM_PROMPT")
	return cfg, err
}

// ParseOptions reads a comma-separated ID list or a JSON array of options. Empty input is an empty list.
func ParseOptions(raw string) ([]Option, error) {
	raw = strings.TrimSpace(raw)
	var list []Option
	switch {
	case raw == "":
		return nil, nil
	case strings.HasPrefix(raw, "["):
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
	default:
		for _, id := range strings.Split(raw, ",") {
			if id = strings.TrimSpace(id); id != "" {
				list = append(list, Option{ID: id})
			}
		}
	}
	seen := map[string]bool{}
	for i := range list {
		o := &list[i]
		if o.ID = strings.TrimSpace(o.ID); o.ID == "" {
			return nil, errors.New("an entry has no id")
		}
		if seen[o.ID] {
			return nil, fmt.Errorf("duplicate id %q", o.ID)
		}
		seen[o.ID] = true
		if o.Name == "" {
			o.Name = o.ID
		}
	}
	return list, nil
}
