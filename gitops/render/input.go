// Package render turns New agent / New team form input into the full Kagent
// bundle (Agent, Harness, WorkerPool, ModelConfig, RemoteMCPServers, prompt
// ConfigMap, worker ServiceAccount, credential-provider RBAC, Keycloak client
// + role mappings + act mapper, oidc/token generators and ExternalSecrets),
// following the owner's home-ops layout and the proven S2/S3/S4/S5 bundles.
package render

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// Config carries the cluster-specific constants of the homelab deployment.
// DefaultConfig returns the values proven by spikes S2–S5; the backend (T28)
// may override them if the deployment moves.
type Config struct {
	Namespace        string // controller watch namespace (ai-agents)
	RealmRef         string // ClusterKeycloakRealm backing the agent clients
	TokenURL         string // Keycloak token endpoint for the Webhook generator
	ModelBaseURL     string // AgentGateway OpenAI-compatible model endpoint
	MCPBaseURL       string // AgentGateway MCP endpoint prefix (…/mcp)
	WorkerImage      string // Substrate ateworker image
	SnapshotLocation string // Substrate snapshot policy location
	DefaultModel     string // cheapest gateway model
	PartOf           string // app.kubernetes.io/part-of label value
}

// DefaultConfig returns the homelab values proven live by the spikes.
func DefaultConfig() Config {
	return Config{
		Namespace:        "ai-agents",
		RealmRef:         "homelab-utils",
		TokenURL:         "https://auth.home.mirceanton.com/realms/Homelab/protocol/openid-connect/token",
		ModelBaseURL:     "https://llm-gw.home.mirceanton.com/v1",
		MCPBaseURL:       "https://mcp-gw.home.mirceanton.com/mcp",
		WorkerImage:      "ghcr.io/kagent-dev/substrate/ateworker-gvisor:v1.0.1",
		SnapshotLocation: "s3://kagent-snapshots/kagent/",
		DefaultModel:     "deepseek-v4.1-flash",
		PartOf:           "harness",
	}
}

// Tool is one selected MCP tool. RequireApproval gates the tool behind a
// human approval (S3: binding-level requireApproval, one binding per group).
// Role optionally names a per-tool Keycloak role (tool.<server>.<tool>)
// defined elsewhere in Git; when set it is mapped in addition to the
// server-level role.
type Tool struct {
	Name            string `json:"name"`
	RequireApproval bool   `json:"requireApproval,omitempty"`
	Role            string `json:"role,omitempty"`
}

// MCPServer selects one catalog MCP server and the individual tools to bind.
// Role is the shared Keycloak role granting the server: nil means the default
// mcp.<name>, an explicit empty string means no server-level mapping (use
// per-tool roles instead), any other value is mapped as given.
type MCPServer struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Role        *string `json:"role,omitempty"`
	Tools       []Tool  `json:"tools"`
}

// AgentInput is the New agent form payload (gitops/templates/README.md).
type AgentInput struct {
	Kind          string      `json:"kind,omitempty"` // "agent" (default)
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	IconURL       string      `json:"iconUrl,omitempty"`
	Model         string      `json:"model,omitempty"` // defaults to Config.DefaultModel
	Instructions  string      `json:"instructions"`
	CredentialRef string      `json:"credentialRef,omitempty"` // existing SOPS Secret name in Git
	MCPServers    []MCPServer `json:"mcpServers,omitempty"`
}

// Member is one team member. The behaviour fields mirror the member's own
// agent (T28 fills them from the catalog at render time). The member is compiled
// into the lead's runtime as an AgentTemplate (S2) that keeps the member's own
// ModelConfig (<name>), prompt, tool allowlist, approval flags and the member
// agent's own RemoteMCPServers (<name>-<server>, with their credentials), so the
// member agent must exist (checked in CI). MCP roles on the servers are the
// member agent's own and are ignored here.
type Member struct {
	Name         string      `json:"name"` // must exist in Git as a specialized agent
	Description  string      `json:"description"`
	Instructions string      `json:"instructions"`
	MCPServers   []MCPServer `json:"mcpServers,omitempty"`
}

// TeamInput is the New team form payload (gitops/templates/README.md).
type TeamInput struct {
	Kind        string `json:"kind,omitempty"` // "team" (default)
	Name        string `json:"name"`
	Description string `json:"description"`
	IconURL     string `json:"iconUrl,omitempty"`
	Model       string `json:"model,omitempty"` // lead model
	// Style is accepted for form compatibility and has no effect: Kagent 1.0.2 runs subAgent members as a handoff,
	// one member at a time, whatever the style (S8). "parallel" is the default.
	Style        string   `json:"style,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	Members      []Member `json:"members"`
}

var dnsName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func validName(name string) error {
	if len(name) == 0 || len(name) > 63 || !dnsName.MatchString(name) {
		return fmt.Errorf("name %q must be a DNS label: lowercase letters, digits and '-', 1–63 characters, starting and ending alphanumeric", name)
	}
	return nil
}

// modelID and toolName are interpolated into YAML without quotes (model: …,
// name: model.…, tools: [- …]), so they must be plain scalars that cannot
// break the structure: no whitespace, quotes or YAML indicators.
var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
var toolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func validModel(model string) error {
	if len(model) > 128 || !modelID.MatchString(model) {
		return fmt.Errorf("model %q must be a gateway model id: letters, digits and . _ : / -, at most 128 characters", model)
	}
	return nil
}

func validToolName(name string) error {
	if len(name) > 128 || !toolName.MatchString(name) {
		return fmt.Errorf("tool name %q must be letters, digits and . _ -, at most 128 characters", name)
	}
	return nil
}

// Size caps keep a single bundle well inside the ConfigMap/etcd limits.
const (
	maxDescription  = 1024
	maxInstructions = 64 << 10
	maxIconURL      = 2048
)

func validSizes(description, instructions, iconURL string) error {
	if len(description) > maxDescription {
		return fmt.Errorf("description is too long (at most %d characters)", maxDescription)
	}
	if len(instructions) > maxInstructions {
		return fmt.Errorf("instructions are too long (at most %d bytes)", maxInstructions)
	}
	if len(iconURL) > maxIconURL {
		return fmt.Errorf("iconUrl is too long (at most %d characters)", maxIconURL)
	}
	return nil
}

func validIconURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("iconUrl %q must be an absolute http(s) URL", raw)
	}
	return nil
}

func validateServers(servers []MCPServer, owner string) error {
	seen := map[string]bool{}
	for _, s := range servers {
		if err := validName(s.Name); err != nil {
			return fmt.Errorf("%s: mcpServers: %w", owner, err)
		}
		if seen[s.Name] {
			return fmt.Errorf("%s: duplicate MCP server %q", owner, s.Name)
		}
		seen[s.Name] = true
		if len(s.Tools) == 0 {
			return fmt.Errorf("%s: MCP server %q selects no tools; remove the server or pick at least one tool", owner, s.Name)
		}
		tools := map[string]bool{}
		for _, t := range s.Tools {
			if err := validToolName(t.Name); err != nil {
				return fmt.Errorf("%s: MCP server %q: %w", owner, s.Name, err)
			}
			if tools[t.Name] {
				return fmt.Errorf("%s: duplicate tool %q on MCP server %q", owner, t.Name, s.Name)
			}
			tools[t.Name] = true
		}
	}
	return nil
}

// Normalize fills defaults and validates an agent input.
func (in *AgentInput) Normalize() error {
	if in.Kind == "" {
		in.Kind = "agent"
	}
	if in.Kind != "agent" {
		return fmt.Errorf("kind %q is not agent; use the team renderer for teams", in.Kind)
	}
	if err := validName(in.Name); err != nil {
		return err
	}
	if strings.TrimSpace(in.Description) == "" {
		return fmt.Errorf("description is required (it is published in the agent card)")
	}
	if strings.TrimSpace(in.Instructions) == "" {
		return fmt.Errorf("instructions are required (they become the system prompt)")
	}
	if err := validIconURL(in.IconURL); err != nil {
		return err
	}
	if err := validSizes(in.Description, in.Instructions, in.IconURL); err != nil {
		return err
	}
	if in.Model == "" {
		in.Model = DefaultConfig().DefaultModel
	}
	if err := validModel(in.Model); err != nil {
		return err
	}
	if in.CredentialRef != "" {
		if err := validName(in.CredentialRef); err != nil {
			return fmt.Errorf("credentialRef: %w", err)
		}
	}
	return validateServers(in.MCPServers, "agent "+in.Name)
}

// Normalize fills defaults and validates a team input.
func (in *TeamInput) Normalize() error {
	if in.Kind == "" {
		in.Kind = "team"
	}
	if in.Kind != "team" {
		return fmt.Errorf("kind %q is not team; use the agent renderer for agents", in.Kind)
	}
	if err := validName(in.Name); err != nil {
		return err
	}
	if strings.TrimSpace(in.Description) == "" {
		return fmt.Errorf("description is required (it is published in the agent card)")
	}
	if err := validIconURL(in.IconURL); err != nil {
		return err
	}
	if err := validSizes(in.Description, in.Instructions, in.IconURL); err != nil {
		return err
	}
	if in.Model == "" {
		in.Model = DefaultConfig().DefaultModel
	}
	if err := validModel(in.Model); err != nil {
		return err
	}
	switch in.Style {
	case "":
		in.Style = "parallel"
	case "parallel", "sequential":
	default:
		return fmt.Errorf("style %q must be parallel or sequential", in.Style)
	}
	if len(in.Members) == 0 {
		return fmt.Errorf("a team needs at least one member")
	}
	seen := map[string]bool{}
	for _, m := range in.Members {
		if err := validName(m.Name); err != nil {
			return fmt.Errorf("members: %w", err)
		}
		if m.Name == in.Name {
			return fmt.Errorf("member %q is the team itself; teams never contain teams", m.Name)
		}
		if seen[m.Name] {
			return fmt.Errorf("duplicate member %q", m.Name)
		}
		seen[m.Name] = true
		if strings.TrimSpace(m.Description) == "" {
			return fmt.Errorf("member %q needs a description (it becomes the subAgent tool description the lead routes on)", m.Name)
		}
		if strings.TrimSpace(m.Instructions) == "" {
			return fmt.Errorf("member %q needs instructions (they become the compiled member's system prompt)", m.Name)
		}
		if err := validSizes(m.Description, m.Instructions, ""); err != nil {
			return fmt.Errorf("member %q: %w", m.Name, err)
		}
		if err := validateServers(m.MCPServers, "member "+m.Name); err != nil {
			return err
		}
	}
	return nil
}

// sortedKeys keeps file output deterministic for golden tests and PR diffs.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
