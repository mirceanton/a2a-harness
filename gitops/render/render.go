package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	"app.ks.yaml.tmpl":            "app.ks.yaml",
	"app-kustomization.yaml.tmpl": "app/kustomization.yaml",
	"identity.yaml.tmpl":          "app/identity.yaml",
	"runtime.yaml.tmpl":           "app/runtime.yaml",
	"credential-access.yaml.tmpl": "app/credential-access.yaml",
	"prompt.configmap.yaml.tmpl":  "app/prompt.configmap.yaml",
	"agent.yaml.tmpl":             "app/agent.yaml",
	"members.yaml.tmpl":           "app/members.yaml",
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
	Kind            string
	Name            string
	RepoDir         string // agents/<name> or teams/<name>
	KName           string // kagent-<name>: KeycloakClient, WorkerPool, Harness
	WorkerSA        string
	PromptCM        string
	OidcName        string
	TokenName       string
	CredRole        string
	Namespace       string
	Description     string
	IconURL         string
	Model           string
	CredentialRef   string
	PromptText      string
	Servers         []serverData
	Bindings        []bindingData
	Members         []memberData
	TeamMembersJSON string
	AppFiles        []string
	Cfg             Config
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
	d.RepoDir = "agents/" + in.Name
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
	d.AppFiles = []string{"identity.yaml", "runtime.yaml", "agent.yaml", "credential-access.yaml", "prompt.configmap.yaml"}
	return execute("agent", d)
}

// Team renders the full team bundle for one teams/<name>/ directory: the
// lead's own bundle plus one AgentTemplate per member (native subAgent
// bindings, S2) and the union of the members' MCP servers, all under the
// lead's identity.
func Team(in TeamInput, cfg Config) (Files, error) {
	if err := in.Normalize(); err != nil {
		return nil, err
	}
	d := names(in.Name, cfg.Namespace)
	d.Kind = "team"
	d.RepoDir = "teams/" + in.Name
	d.Description = in.Description
	d.IconURL = in.IconURL
	d.Model = in.Model
	d.Cfg = cfg
	d.PromptText = leadPrompt(in)

	// Union of the members' MCP servers: one RemoteMCPServer + role mappings
	// per distinct server, under the lead's identity. Each member keeps its
	// own tool allowlist in its AgentTemplate bindings.
	byName := map[string]int{}
	for _, m := range in.Members {
		for _, s := range m.MCPServers {
			sd := resolveServer(s, in.Name, d.KName, cfg.MCPBaseURL)
			if i, ok := byName[s.Name]; ok {
				prev := d.Servers[i]
				if prev.Role != sd.Role {
					return nil, fmt.Errorf("member %q: MCP server %q has conflicting role %q (already %q); members must agree on the server role", m.Name, s.Name, sd.Role, prev.Role)
				}
				seen := map[string]bool{}
				for _, tr := range prev.ToolRoles {
					seen[tr.Role] = true
				}
				for _, tr := range sd.ToolRoles {
					if !seen[tr.Role] {
						d.Servers[i].ToolRoles = append(d.Servers[i].ToolRoles, tr)
					}
				}
				continue
			}
			byName[s.Name] = len(d.Servers)
			d.Servers = append(d.Servers, sd)
		}
	}

	refs := make([]map[string]string, 0, len(in.Members))
	for _, m := range in.Members {
		md := memberData{
			Name:         m.Name,
			TemplateName: in.Name + "-" + m.Name,
			Description:  m.Description,
			Instructions: m.Instructions,
		}
		for _, s := range m.MCPServers {
			md.Bindings = append(md.Bindings, bindings(in.Name+"-"+s.Name, s.Tools)...)
		}
		d.Members = append(d.Members, md)
		refs = append(refs, map[string]string{"namespace": cfg.Namespace, "name": m.Name})
	}
	membersJSON, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	d.TeamMembersJSON = string(membersJSON)
	d.AppFiles = []string{"identity.yaml", "runtime.yaml", "agent.yaml", "members.yaml", "credential-access.yaml", "prompt.configmap.yaml"}
	return execute("team", d)
}

func leadPrompt(in TeamInput) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are the lead of the %s team. You do no work yourself: delegate every request to the member best suited for it, then combine the members' results into one answer.\n\nMembers:\n", in.Name)
	for _, m := range in.Members {
		fmt.Fprintf(&b, "- %s: %s\n", m.Name, m.Description)
	}
	if in.Style == "sequential" {
		b.WriteString("\nAsk members one at a time, in the order that fits the request, and build on each answer.\n")
	} else {
		b.WriteString("\nAsk members in parallel when their parts are independent, then combine their findings.\n")
	}
	b.WriteString("Some member tools require human approval. When a tool call pauses for approval, wait for the decision; if it is rejected, report that to the user and do not retry the same call.\n")
	if strings.TrimSpace(in.Instructions) != "" {
		b.WriteString("\n" + strings.TrimRight(in.Instructions, "\n") + "\n")
	}
	return b.String()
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
