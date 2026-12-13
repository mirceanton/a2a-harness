package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"

	"github.com/mirceanton/a2a-harness/gitops"
)

// Files maps repo-relative paths (inside one agents/<name>/ or teams/<name>/
// directory) to rendered YAML. Iteration order is not meaningful; use Write
// for deterministic output.
type Files map[string][]byte

// fileLayout maps template base names to output paths. Common templates are
// shared by both kinds; agent.yaml.tmpl and prompt.configmap.yaml.tmpl exist
// once per kind directory and are parsed in separate sets.
var fileLayout = map[string]string{
	"kustomization.yaml.tmpl":     "kustomization.yaml",
	"identity.yaml.tmpl":          "identity.yaml",
	"runtime.yaml.tmpl":           "runtime.yaml",
	"credential-access.yaml.tmpl": "credential-access.yaml",
	"prompt.configmap.yaml.tmpl":  "prompt.configmap.yaml",
	"agent.yaml.tmpl":             "agent.yaml",
	"members.yaml.tmpl":           "members.yaml",
}

type bindingData struct {
	ServerObjectName string
	Tools            []string
	RequireApproval  bool
}

type toolRoleData struct {
	Role        string
	MappingName string
}

type serverData struct {
	Name            string // catalog server name (utils)
	ObjectName      string // RemoteMCPServer object name (<agent>-utils)
	URL             string
	Description     string
	Role            string // resolved shared role, "" = no server-level mapping
	RoleMappingName string
	ToolRoles       []toolRoleData
}

type memberData struct {
	Name         string
	TemplateName string
	Description  string
	Instructions string
	Bindings     []bindingData
}

type bundleData struct {
	Kind      string
	Name      string
	KName     string // kagent-<name>: KeycloakClient, WorkerPool, Harness
	WorkerSA  string
	PromptCM  string
	OidcName  string
	TokenName string
	CredRole  string
	// CredentialSecrets are the token Secrets the runtime sends to MCP servers (credential-provider RBAC): an
	// agent's own, a team's members' own.
	CredentialSecrets []string
	Namespace         string
	Description       string
	IconURL           string
	Model             string
	CredentialRef     string
	PromptText        string
	Servers           []serverData
	Bindings          []bindingData
	Members           []memberData
	TeamMembersJSON   string
	AppFiles          []string
	Cfg               Config
}

func names(name, namespace string) (d bundleData) {
	d.Name = name
	d.KName = "kagent-" + name
	d.WorkerSA = d.KName + "-worker"
	d.PromptCM = d.KName + "-prompt"
	d.OidcName = d.KName + "-oidc"
	d.TokenName = d.KName + "-token"
	d.CredRole = "substrate-credential-provider-" + name
	d.Namespace = namespace
	return d
}

// resolveServer turns one input MCP server into template data. objectPrefix
// is the Agent name; role mappings hang off kagent-<name>.
func resolveServer(s MCPServer, objectPrefix, kName, mcpBaseURL string) serverData {
	sd := serverData{
		Name:            s.Name,
		ObjectName:      objectPrefix + "-" + s.Name,
		URL:             strings.TrimRight(mcpBaseURL, "/") + "/" + s.Name,
		Description:     s.Description,
		RoleMappingName: kName + "-mcp-" + s.Name,
	}
	if sd.Description == "" {
		sd.Description = s.Name + " MCP via AgentGateway"
	}
	switch {
	case s.Role == nil:
		sd.Role = "mcp." + s.Name
	case *s.Role != "":
		sd.Role = *s.Role
	}
	seenRole := map[string]bool{}
	for _, t := range s.Tools {
		if t.Role == "" || seenRole[t.Role] {
			continue
		}
		seenRole[t.Role] = true
		sd.ToolRoles = append(sd.ToolRoles, toolRoleData{
			Role:        t.Role,
			MappingName: kName + "-" + s.Name + "-" + strings.ReplaceAll(t.Name, "_", "-"),
		})
	}
	return sd
}

// bindings splits one server's tools into a free and an approval-gated
// binding (S3: requireApproval is binding-level, so one server with mixed
// tools becomes two bindings).
func bindings(objectName string, tools []Tool) []bindingData {
	var free, gated []string
	for _, t := range tools {
		if t.RequireApproval {
			gated = append(gated, t.Name)
		} else {
			free = append(free, t.Name)
		}
	}
	var out []bindingData
	if len(free) > 0 {
		out = append(out, bindingData{ServerObjectName: objectName, Tools: free})
	}
	if len(gated) > 0 {
		out = append(out, bindingData{ServerObjectName: objectName, Tools: gated, RequireApproval: true})
	}
	return out
}

func templateFuncs() template.FuncMap {
	return template.FuncMap{
		// q renders a YAML-safe single-line scalar.
		"q": func(s string) string {
			b, err := yaml.Marshal(s)
			if err == nil {
				out := strings.TrimSuffix(string(b), "\n")
				if !strings.Contains(out, "\n") {
					return out
				}
			}
			jb, err := json.Marshal(s)
			if err != nil {
				return fmt.Sprintf("%q", s)
			}
			return string(jb)
		},
		// indent renders a block-scalar body with n spaces of indentation.
		"indent": func(n int, s string) string {
			pad := strings.Repeat(" ", n)
			lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
			for i, l := range lines {
				if l != "" {
					lines[i] = pad + l
				}
			}
			return strings.Join(lines, "\n")
		},
	}
}

func execute(kind string, d bundleData) (Files, error) {
	tmpl := template.New("").Funcs(templateFuncs())
	tmpl, err := tmpl.ParseFS(gitops.Templates, "templates/common/*.tmpl", "templates/"+kind+"/*.tmpl")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	files := Files{}
	for _, t := range tmpl.Templates() {
		out, ok := fileLayout[t.Name()]
		if !ok || t.Tree == nil || t.Root == nil {
			continue
		}
		// The common templates are shared; a bundle emits only the files it lists (a team has no identity.yaml).
		if out != "kustomization.yaml" && !slices.Contains(d.AppFiles, out) {
			continue
		}
		var buf bytes.Buffer
		if err := t.Execute(&buf, d); err != nil {
			return nil, fmt.Errorf("render %s: %w", out, err)
		}
		// Trim markers can eat the final newline; YAML files end with one.
		files[out] = append(bytes.TrimRight(buf.Bytes(), "\n"), '\n')
	}
	return files, nil
}

// Agent renders the full agent bundle for one agents/<name>/ directory.
func Agent(in AgentInput, cfg Config) (Files, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	d := names(in.Name, cfg.Namespace)
	d.Kind = "agent"
	d.Description = in.Description
	d.IconURL = in.IconURL
	d.Model = in.Model
	d.CredentialRef = in.CredentialRef
	d.PromptText = in.Instructions
	d.Cfg = cfg
	for _, s := range in.MCPServers {
		sd := resolveServer(s, in.Name, d.KName, cfg.MCPBaseURL)
		d.Servers = append(d.Servers, sd)
		d.Bindings = append(d.Bindings, bindings(sd.ObjectName, s.Tools)...)
	}
	d.CredentialSecrets = []string{d.TokenName}
	d.AppFiles = []string{"identity.yaml", "runtime.yaml", "agent.yaml", "credential-access.yaml", "prompt.configmap.yaml"}
	return execute("agent", d)
}

// Team renders the full team bundle for one teams/<name>/ directory (S2, S8): the lead (ModelConfig with
// tokenPassthrough, Agent with one native subAgent binding per member, runtime, prompt) and one AgentTemplate per
// member, compiled into the lead's runtime. A member keeps its own ModelConfig, prompt, tool allowlist, approval
// flags and the member agent's own RemoteMCPServers (<member>-<server>) with their headersFrom credentials; the
// lead holds no identity of its own, so no identity.yaml is rendered.
func Team(in TeamInput, cfg Config) (Files, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	d := names(in.Name, cfg.Namespace)
	d.Kind = "team"
	d.Description = in.Description
	d.IconURL = in.IconURL
	d.Model = in.Model
	d.Cfg = cfg
	d.PromptText = leadPrompt(in)

	refs := make([]map[string]string, 0, len(in.Members))
	for _, m := range in.Members {
		md := memberData{
			Name:         m.Name,
			TemplateName: in.Name + "-" + m.Name,
			Description:  m.Description,
			Instructions: memberPrompt(m.Instructions),
		}
		for _, s := range m.MCPServers {
			md.Bindings = append(md.Bindings, bindings(m.Name+"-"+s.Name, s.Tools)...)
		}
		if len(m.MCPServers) > 0 {
			d.CredentialSecrets = append(d.CredentialSecrets, "kagent-"+m.Name+"-token")
		}
		d.Members = append(d.Members, md)
		refs = append(refs, map[string]string{"namespace": cfg.Namespace, "name": m.Name})
	}
	membersJSON, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	d.TeamMembersJSON = string(membersJSON)
	d.AppFiles = []string{"runtime.yaml", "agent.yaml", "members.yaml", "prompt.configmap.yaml"}
	if len(d.CredentialSecrets) > 0 {
		d.AppFiles = []string{"runtime.yaml", "agent.yaml", "members.yaml", "credential-access.yaml", "prompt.configmap.yaml"}
	}
	return execute("team", d)
}

// leadPrompt is written for Kagent 1.0.2's handoff semantics (S8): the lead transfers the conversation to one
// member, who answers the user directly and can transfer back; the lead never sees a member's result, so it cannot
// run members in parallel or merge their answers.
func leadPrompt(in TeamInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are the lead of the %s team. You do no work yourself: you route each request to the member best suited to it.\n\nMembers:\n", in.Name)
	for _, m := range in.Members {
		fmt.Fprintf(&b, "- %s: %s\n", m.Name, m.Description)
	}
	b.WriteString("\nHow you work:\n")
	b.WriteString("- Hand the conversation over with transfer_to_agent, naming the one member whose description fits the request. The member answers the user directly; do not repeat or rewrite its answer.\n")
	b.WriteString("- When a member hands the conversation back to you, decide whether the request is done. If part of it is left for another member, transfer to that member next; otherwise confirm briefly that the request is complete.\n")
	b.WriteString("- You cannot ask several members at once or combine their answers. If a request spans several members, take the parts one after the other, and say which part you are handing over.\n")
	b.WriteString("- If no member fits, say so and ask the user to rephrase; do not answer from your own knowledge.\n")
	b.WriteString("Some member tools require human approval. When a tool call pauses for approval, wait for the decision; if it is rejected, report that to the user and do not retry the same call.\n")
	if strings.TrimSpace(in.Instructions) != "" {
		b.WriteString("\n" + strings.TrimRight(in.Instructions, "\n") + "\n")
	}
	return b.String()
}

// memberPrompt appends the handoff rule to a member's own instructions: it answers the user itself, and gives the
// conversation back to the lead when the request is not (only) its own.
func memberPrompt(instructions string) string {
	return strings.TrimRight(instructions, "\n") + "\n\nYou are a member of a team. Answer the user directly with your own tools. When the request is outside your area, or once your part is done and another member's part remains, transfer back to the team lead (transfer_to_agent) with one line on what is left.\n"
}

// Write writes files under dir, creating parent directories. Existing files
// are overwritten; the caller (CLI or T28) owns the target directory.
func Write(dir string, files Files) error {
	for _, rel := range sortedKeys(files) {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, files[rel], 0o644); err != nil {
			return err
		}
	}
	return nil
}
