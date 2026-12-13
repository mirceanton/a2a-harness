package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Golden tests: the committed examples/valid bundles ARE the golden files.
// Regenerate them after intentional template changes with:
//
//	go run ./cmd/render -kind agent -in examples/inputs/agent-media.json   -out examples/valid/agents/media-agent
//	go run ./cmd/render -kind agent -in examples/inputs/agent-storage.json -out examples/valid/agents/storage-agent
//	go run ./cmd/render -kind team  -in examples/inputs/team-media.json    -out examples/valid/teams/media-team
func TestGolden(t *testing.T) {
	cases := []struct {
		kind  string
		input string
		dir   string
	}{
		{"agent", "agent-media.json", "agents/media-agent"},
		{"agent", "agent-storage.json", "agents/storage-agent"},
		{"team", "team-media.json", "teams/media-team"},
	}
	for _, tc := range cases {
		t.Run(tc.dir, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "examples", "inputs", tc.input))
			if err != nil {
				t.Fatal(err)
			}
			var files Files
			switch tc.kind {
			case "agent":
				var in AgentInput
				mustJSON(t, data, &in)
				files, err = Agent(in, DefaultConfig())
			case "team":
				var in TeamInput
				mustJSON(t, data, &in)
				files, err = Team(in, DefaultConfig())
			}
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			goldenDir := filepath.Join("..", "examples", "valid", tc.dir)
			// Every rendered file matches the committed golden byte for byte.
			for _, rel := range sortedKeys(files) {
				golden, err := os.ReadFile(filepath.Join(goldenDir, rel))
				if err != nil {
					t.Errorf("golden file missing (regenerate examples/valid): %v", err)
					continue
				}
				if !bytes.Equal(files[rel], golden) {
					t.Errorf("%s differs from golden; regenerate examples/valid if the change is intentional", rel)
				}
				assertValidYAML(t, rel, files[rel])
			}
			// No stale golden files the renderer no longer emits.
			err = filepath.WalkDir(goldenDir, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				rel, _ := filepath.Rel(goldenDir, p)
				if _, ok := files[filepath.ToSlash(rel)]; !ok {
					t.Errorf("stale golden file %s (renderer no longer emits it)", rel)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			// Deterministic: a second render is identical.
			var again Files
			switch tc.kind {
			case "agent":
				var in AgentInput
				mustJSON(t, data, &in)
				again, err = Agent(in, DefaultConfig())
			case "team":
				var in TeamInput
				mustJSON(t, data, &in)
				again, err = Team(in, DefaultConfig())
			}
			if err != nil {
				t.Fatal(err)
			}
			for rel, content := range files {
				if !bytes.Equal(content, again[rel]) {
					t.Errorf("%s: render is not deterministic", rel)
				}
			}
		})
	}
}

func mustJSON(t *testing.T, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatal(err)
	}
}

func assertValidYAML(t *testing.T, name string, content []byte) {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(content))
	for {
		var v any
		err := dec.Decode(&v)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			t.Errorf("%s: invalid YAML: %v", name, err)
			return
		}
	}
}

func TestAgentValidation(t *testing.T) {
	base := func() AgentInput {
		return AgentInput{
			Name:         "ok-agent",
			Description:  "d",
			Instructions: "i",
		}
	}
	cases := []struct {
		name   string
		mutate func(*AgentInput)
		want   string
	}{
		{"bad name", func(in *AgentInput) { in.Name = "Bad_Name" }, "DNS label"},
		{"no description", func(in *AgentInput) { in.Description = "" }, "description is required"},
		{"no instructions", func(in *AgentInput) { in.Instructions = "" }, "instructions are required"},
		{"bad icon", func(in *AgentInput) { in.IconURL = "ftp://x/y" }, "http(s) URL"},
		{"bad credential", func(in *AgentInput) { in.CredentialRef = "Not A Secret" }, "credentialRef"},
		{"yaml injection in model", func(in *AgentInput) { in.Model = "flash\nkind: ClusterRoleBinding" }, "model"},
		{"model with spaces", func(in *AgentInput) { in.Model = "not a model" }, "model"},
		{"yaml injection in tool", func(in *AgentInput) {
			in.MCPServers = []MCPServer{{Name: "utils", Tools: []Tool{{Name: "x\n---\nkind: Secret"}}}}
		}, "tool name"},
		{"tool with spaces", func(in *AgentInput) {
			in.MCPServers = []MCPServer{{Name: "utils", Tools: []Tool{{Name: "bad tool"}}}}
		}, "tool name"},
		{"empty tool name", func(in *AgentInput) {
			in.MCPServers = []MCPServer{{Name: "utils", Tools: []Tool{{Name: ""}}}}
		}, "tool name"},
		{"oversize description", func(in *AgentInput) { in.Description = strings.Repeat("d", maxDescription+1) }, "description is too long"},
		{"oversize instructions", func(in *AgentInput) { in.Instructions = strings.Repeat("i", maxInstructions+1) }, "instructions are too long"},
		{"server no tools", func(in *AgentInput) {
			in.MCPServers = []MCPServer{{Name: "utils"}}
		}, "selects no tools"},
		{"duplicate server", func(in *AgentInput) {
			in.MCPServers = []MCPServer{
				{Name: "utils", Tools: []Tool{{Name: "a"}}},
				{Name: "utils", Tools: []Tool{{Name: "b"}}},
			}
		}, "duplicate MCP server"},
		{"duplicate tool", func(in *AgentInput) {
			in.MCPServers = []MCPServer{{Name: "utils", Tools: []Tool{{Name: "a"}, {Name: "a"}}}}
		}, "duplicate tool"},
		{"wrong kind", func(in *AgentInput) { in.Kind = "team" }, "not agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.mutate(&in)
			_, err := Agent(in, DefaultConfig())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestTeamValidation(t *testing.T) {
	member := Member{Name: "m-one", Description: "d", Instructions: "i"}
	base := func() TeamInput {
		return TeamInput{Name: "ok-team", Description: "d", Members: []Member{member}}
	}
	cases := []struct {
		name   string
		mutate func(*TeamInput)
		want   string
	}{
		{"no members", func(in *TeamInput) { in.Members = nil }, "at least one member"},
		{"self member", func(in *TeamInput) { in.Members = []Member{{Name: "ok-team", Description: "d", Instructions: "i"}} }, "teams never contain teams"},
		{"duplicate member", func(in *TeamInput) { in.Members = []Member{member, member} }, "duplicate member"},
		{"bad style", func(in *TeamInput) { in.Style = "yolo" }, "parallel or sequential"},
		{"yaml injection in model", func(in *TeamInput) { in.Model = "flash\nkind: Secret" }, "model"},
		{"member no description", func(in *TeamInput) { in.Members[0].Description = "" }, "needs a description"},
		{"member no instructions", func(in *TeamInput) { in.Members[0].Instructions = "" }, "needs instructions"},
		{"wrong kind", func(in *TeamInput) { in.Kind = "agent" }, "not team"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.mutate(&in)
			_, err := Team(in, DefaultConfig())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

// S8: no bundle carries a model credential. The ModelConfig forwards the caller's bearer, and nothing renders the
// per-agent model token wiring or the model.<id> role mapping.
func TestModelConfigsUseTokenPassthrough(t *testing.T) {
	agent, err := Agent(AgentInput{Name: "pt-agent", Description: "d", Instructions: "i", Model: "qwen3.8-flash",
		MCPServers: []MCPServer{{Name: "utils", Tools: []Tool{{Name: "utils_calculate"}}}}}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	team, err := Team(TeamInput{Name: "pt-team", Description: "d", Members: []Member{{Name: "pt-agent", Description: "d", Instructions: "i"}}}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string]Files{"agent": agent, "team": team} {
		var model map[string]any
		dec := yaml.NewDecoder(bytes.NewReader(files["agent.yaml"]))
		for {
			var v map[string]any
			if err := dec.Decode(&v); err != nil {
				break
			}
			if v["kind"] == "ModelConfig" {
				model = v
			}
		}
		if model == nil {
			t.Fatalf("%s: no ModelConfig rendered", name)
		}
		spec := model["spec"].(map[string]any)
		if spec["tokenPassthrough"] != true {
			t.Errorf("%s: ModelConfig must set tokenPassthrough: %v", name, spec)
		}
		for _, k := range []string{"apiKeySecret", "apiKeySecretKey"} {
			if _, ok := spec[k]; ok {
				t.Errorf("%s: ModelConfig must not set %s (mutually exclusive with tokenPassthrough)", name, k)
			}
		}
		if base := spec["openAI"].(map[string]any)["baseUrl"]; base != DefaultConfig().ModelBaseURL {
			t.Errorf("%s: the token may only go to the gateway, got %v", name, base)
		}
		for path, content := range files {
			if strings.Contains(string(content), "model.qwen3.8-flash") || strings.Contains(string(content), "-model\n") {
				t.Errorf("%s: %s maps a model role; model access comes from the user's token", name, path)
			}
		}
	}
	// The agent's token still authenticates its MCP routes.
	if !strings.Contains(string(agent["agent.yaml"]), "key: authorization") || !strings.Contains(string(agent["identity.yaml"]), "kagent-pt-agent-token") {
		t.Error("an agent keeps its client token for MCP (headersFrom)")
	}
}

// S8: team members are compiled into the lead's runtime but keep their own model, tools and credentials; the lead
// holds no identity.
func TestTeamMembersKeepTheirOwnModelServersAndCredentials(t *testing.T) {
	in := TeamInput{
		Name: "crew", Description: "d",
		Members: []Member{
			{Name: "m-one", Description: "d1", Instructions: "one", MCPServers: []MCPServer{{Name: "utils", Tools: []Tool{{Name: "a"}, {Name: "b", RequireApproval: true}}}}},
			{Name: "m-two", Description: "d2", Instructions: "two", MCPServers: []MCPServer{{Name: "utils", Tools: []Tool{{Name: "c"}}}, {Name: "loki", Tools: []Tool{{Name: "q"}}}}},
			{Name: "m-bare", Description: "d3", Instructions: "no tools"},
		},
	}
	files, err := Team(in, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["identity.yaml"]; ok {
		t.Error("a team's lead holds no credential: no identity.yaml")
	}
	if strings.Contains(string(files["agent.yaml"]), "kind: RemoteMCPServer") {
		t.Error("the team must reuse the members' own RemoteMCPServers, not render a union under the lead")
	}
	members := string(files["members.yaml"])
	for _, want := range []string{
		"name: crew-m-one", "name: crew-m-two", "name: crew-m-bare",
		"modelConfig:\n    name: m-one", "modelConfig:\n    name: m-two", // the member's own ModelConfig
		"name: m-one-utils", "name: m-two-utils", "name: m-two-loki", // the member agent's own servers
		"requireApproval: true",
		"transfer back to the team lead",
	} {
		if !strings.Contains(members, want) {
			t.Errorf("members.yaml lacks %q:\n%s", want, members)
		}
	}
	if strings.Contains(members, "name: crew-utils") {
		t.Error("members must not bind a team-level union server")
	}
	cred := string(files["credential-access.yaml"])
	if !strings.Contains(cred, "[kagent-m-one-token, kagent-m-two-token]") {
		t.Errorf("credential access must name exactly the members that use MCP servers:\n%s", cred)
	}
	kust := string(files["kustomization.yaml"])
	if strings.Contains(kust, "identity.yaml") || !strings.Contains(kust, "./credential-access.yaml") {
		t.Errorf("kustomization lists the wrong files:\n%s", kust)
	}
	if prompt := string(files["prompt.configmap.yaml"]); !strings.Contains(prompt, "transfer_to_agent") || strings.Contains(prompt, "in parallel") {
		t.Errorf("the lead prompt must describe handoff, not parallel delegation:\n%s", prompt)
	}
}

// A team whose members use no MCP server renders no credential Role: an empty resourceNames would match every Secret.
func TestTeamWithoutMemberServersRendersNoCredentialRole(t *testing.T) {
	files, err := Team(TeamInput{Name: "bare-team", Description: "d", Members: []Member{{Name: "m", Description: "d", Instructions: "i"}}}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["credential-access.yaml"]; ok {
		t.Error("no member credentials: no credential-access.yaml")
	}
	if strings.Contains(string(files["kustomization.yaml"]), "credential-access.yaml") {
		t.Error("the kustomization must not list a file that does not exist")
	}
}

// TestApprovalSplit checks the S3 binding shape: one server with mixed tools
// renders exactly two bindings, the gated one carrying requireApproval.
func TestApprovalSplit(t *testing.T) {
	in := AgentInput{
		Name:         "split-agent",
		Description:  "d",
		Instructions: "i",
		MCPServers: []MCPServer{{
			Name:  "utils",
			Tools: []Tool{{Name: "utils_get_current_datetime"}, {Name: "utils_calculate", RequireApproval: true}},
		}},
	}
	files, err := Agent(in, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	// agent.yaml is ModelConfig + RemoteMCPServer + Agent; take the last doc.
	dec := yaml.NewDecoder(bytes.NewReader(files["agent.yaml"]))
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		if m, ok := v.(map[string]any); ok && m["kind"] == "Agent" {
			doc = m
		}
	}
	if doc == nil {
		t.Fatal("no Agent document rendered")
	}
	spec := doc["spec"].(map[string]any)
	inline := spec["template"].(map[string]any)["inline"].(map[string]any)
	tools := inline["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("want 2 bindings (free + gated), got %d", len(tools))
	}
	gated := tools[1].(map[string]any)["mcp"].(map[string]any)
	if gated["requireApproval"] != true {
		t.Fatalf("second binding must requireApproval: true, got %v", gated)
	}
	free := tools[0].(map[string]any)["mcp"].(map[string]any)
	if _, ok := free["requireApproval"]; ok {
		t.Fatal("free binding must not set requireApproval")
	}
}

// The repository has one Flux Kustomization: a bundle is plain objects plus a kustomize config, never a per-agent
// Flux Kustomization, and identity objects stay prune-disabled.
func TestBundleHasNoFluxKustomizationAndIsFlat(t *testing.T) {
	agent, err := Agent(AgentInput{Name: "flat-agent", Description: "d", Instructions: "i"}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	team, err := Team(TeamInput{Name: "flat-team", Description: "d", Members: []Member{{Name: "flat-agent", Description: "d", Instructions: "i"}}}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string]Files{"agent": agent, "team": team} {
		for path, content := range files {
			if strings.Contains(path, "/") || path == "app.ks.yaml" {
				t.Errorf("%s: %s: bundle files live directly in the directory", name, path)
			}
			if bytes.Contains(content, []byte("apiVersion: kustomize.toolkit.fluxcd.io")) {
				t.Errorf("%s: %s: a Flux Kustomization must not be rendered", name, path)
			}
		}
		kust := string(files["kustomization.yaml"])
		if !strings.Contains(kust, "namespace: ai-agents") {
			t.Errorf("%s: the kustomization must set the namespace itself:\n%s", name, kust)
		}
		for path := range files {
			if path != "kustomization.yaml" && !strings.Contains(kust, "./"+path) {
				t.Errorf("%s: kustomization does not list %s", name, path)
			}
		}
		if identity, ok := files["identity.yaml"]; ok && !strings.Contains(string(identity), "kustomize.toolkit.fluxcd.io/prune: disabled") {
			t.Errorf("%s: identity objects must stay prune-disabled", name)
		}
	}
}
