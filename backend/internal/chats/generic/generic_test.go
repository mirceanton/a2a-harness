package generic

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/chats"
)

type fakeRunner struct {
	turns []a2a.Turn
	err   error
}

func (f *fakeRunner) Send(_ context.Context, t a2a.Turn) (*a2a.Run, error) {
	f.turns = append(f.turns, t)
	return nil, f.err
}

func testConfig() Config {
	return Config{
		Agent:      a2a.AgentRef{Namespace: "ai-agents", Name: "generic-agent"},
		Models:     []Option{{ID: "model-a", Name: "Model A", Description: "fast"}, {ID: "model-b", Name: "model-b"}},
		MCPServers: []Option{{ID: "echo", Name: "Echo", CredentialMode: "agent"}, {ID: "gh", Name: "gh", CredentialMode: "user"}},
	}
}

func newGeneric(cfg Config) (*Generic, *fakeRunner) {
	r := &fakeRunner{}
	return NewWithConfig(func() Runner { return r }, cfg), r
}

func TestEveryTurnCarriesTheChatsCurrentConfigAndTheUsersToken(t *testing.T) {
	cfg := testConfig()
	cfg.SystemPrompt = "Be brief."
	g, runner := newGeneric(cfg)
	owner, thread := uuid.New(), uuid.New()
	file := a2a.FileRef{Name: "a.txt", ContentType: "text/plain", Bytes: []byte("hi")}

	turns := []chats.ModelTurn{
		{Owner: owner, Thread: thread, Model: "model-a", MCPServers: []string{"echo", "gh"}, Text: "one", Token: "tok-1", Files: []a2a.FileRef{file}},
		{Owner: owner, Thread: thread, Model: "model-b", Text: "two", Token: "tok-2"}, // changed model, no servers
	}
	for _, turn := range turns {
		if err := g.SendModelTurn(context.Background(), turn); err != nil {
			t.Fatal(err)
		}
	}

	if len(runner.turns) != 2 {
		t.Fatalf("turns = %d", len(runner.turns))
	}
	first, second := runner.turns[0], runner.turns[1]
	if first.Agent != cfg.Agent || !first.Model || first.Owner != owner || first.Thread != thread || first.AgentName != "" {
		t.Fatalf("first = %+v", first)
	}
	if first.Token != "tok-1" || second.Token != "tok-2" || first.Text != "one" || len(first.Files) != 1 || first.Files[0].Name != "a.txt" {
		t.Fatalf("token, text or files wrong: %+v", first)
	}
	want := map[string]any{"model": "model-a", "mcpServers": []string{"echo", "gh"}, "systemPrompt": "Be brief."}
	if got := first.Metadata[MetadataKey]; !equalJSON(got, want) {
		t.Fatalf("metadata = %v", got)
	}
	want = map[string]any{"model": "model-b", "mcpServers": []string{}, "systemPrompt": "Be brief."}
	if got := second.Metadata[MetadataKey]; !equalJSON(got, want) {
		t.Fatalf("second metadata = %v", got)
	}
}

func TestSystemPromptIsOmittedWhenNotConfigured(t *testing.T) {
	g, runner := newGeneric(testConfig())
	if err := g.SendModelTurn(context.Background(), chats.ModelTurn{Model: "model-a", Text: "x", Token: "t"}); err != nil {
		t.Fatal(err)
	}
	cfg := runner.turns[0].Metadata[MetadataKey].(map[string]any)
	if _, ok := cfg["systemPrompt"]; ok {
		t.Fatalf("systemPrompt sent: %v", cfg)
	}
}

func TestAllowlistRefusesOtherModelsAndServers(t *testing.T) {
	g, runner := newGeneric(testConfig())
	for _, turn := range []chats.ModelTurn{
		{Model: "gpt-9", Text: "x", Token: "t"},
		{Model: "model-a", MCPServers: []string{"echo", "shell"}, Text: "x", Token: "t"},
		{Model: "", Text: "x", Token: "t"},
	} {
		err := g.SendModelTurn(context.Background(), turn)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%+v: err = %v", turn, err)
		}
		if g.ValidateModelTarget(turn.Model, turn.MCPServers) == nil {
			t.Fatalf("%+v: target validation accepted it", turn)
		}
	}
	if len(runner.turns) != 0 {
		t.Fatal("a refused turn reached the agent")
	}
}

func TestRunnerFailuresAreReturned(t *testing.T) {
	g, runner := newGeneric(testConfig())
	runner.err = a2a.ErrBusy
	if err := g.SendModelTurn(context.Background(), chats.ModelTurn{Model: "model-a", Token: "t"}); !errors.Is(err, a2a.ErrBusy) {
		t.Fatalf("err = %v", err)
	}
	if err := NewWithConfig(func() Runner { return nil }, testConfig()).SendModelTurn(context.Background(), chats.ModelTurn{Model: "model-a"}); err == nil {
		t.Fatal("no runner should be an error")
	}
}

func TestPickersListWhatIsConfigured(t *testing.T) {
	g, _ := newGeneric(testConfig())
	models := g.Models(context.Background())
	if len(models) != 2 || models[0].Id != "model-a" || models[0].DisplayName != "Model A" || models[0].Description != "fast" || models[1].DisplayName != "model-b" {
		t.Fatalf("models = %v", models)
	}
	servers := g.McpServers(context.Background())
	if len(servers) != 2 || servers[1].Id != "gh" || servers[1].CredentialMode != "user" || servers[0].Name != "Echo" {
		t.Fatalf("servers = %v", servers)
	}
}

func TestGenericAgentIsNeverAnAutomationTarget(t *testing.T) {
	g, _ := newGeneric(testConfig())
	for _, c := range [][2]string{{"ai-agents", "generic-agent"}, {"", "generic-agent"}} {
		if err := g.CheckAutomationTarget(c[0], c[1]); !errors.Is(err, ErrAutomationTarget) {
			t.Fatalf("%v: err = %v", c, err)
		}
	}
	for _, c := range [][2]string{{"ai-agents", "cluster-doctor"}, {"elsewhere", "generic-agent"}} {
		if err := g.CheckAutomationTarget(c[0], c[1]); err != nil {
			t.Fatalf("%v: err = %v", c, err)
		}
	}
	if !g.IsAgent("ai-agents", "generic-agent") || g.IsAgent("ai-agents", "x") {
		t.Fatal("IsAgent")
	}
}

func TestParseOptions(t *testing.T) {
	got, err := ParseOptions(" a, b ,,c ")
	if err != nil || len(got) != 3 || got[1].ID != "b" || got[1].Name != "b" {
		t.Fatalf("list: %v %v", got, err)
	}
	got, err = ParseOptions(`[{"id":"x","name":"X","description":"d","credentialMode":"user"},{"id":"y"}]`)
	if err != nil || got[0].Name != "X" || got[0].CredentialMode != "user" || got[1].Name != "y" {
		t.Fatalf("json: %v %v", got, err)
	}
	if got, err = ParseOptions(""); err != nil || got != nil {
		t.Fatalf("empty: %v %v", got, err)
	}
	for _, bad := range []string{`[{"id":""}]`, `[{"id":"a"},{"id":"a"}]`, `[{"id":`, "a,a"} {
		if _, err = ParseOptions(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	t.Setenv("HARNESS_GENERIC_MODELS", "m1,m2")
	t.Setenv("HARNESS_GENERIC_MCP_SERVERS", `[{"id":"echo","credentialMode":"agent"}]`)
	t.Setenv("HARNESS_GENERIC_AGENT", "kagent/chat")
	t.Setenv("HARNESS_GENERIC_SYSTEM_PROMPT", "Hi")
	cfg, err := LoadConfig()
	if err != nil || cfg.Agent.String() != "kagent/chat" || len(cfg.Models) != 2 || cfg.MCPServers[0].CredentialMode != "agent" || cfg.SystemPrompt != "Hi" {
		t.Fatalf("%+v %v", cfg, err)
	}
	t.Setenv("HARNESS_GENERIC_AGENT", "nonamespace")
	if _, err = LoadConfig(); err == nil {
		t.Fatal("bad agent accepted")
	}
	t.Setenv("HARNESS_GENERIC_AGENT", "")
	if cfg, err = LoadConfig(); err != nil || cfg.Agent != DefaultAgent {
		t.Fatalf("default agent: %+v %v", cfg, err)
	}
}
