package credentials

import (
	"strings"
	"testing"
)

const githubYAML = `
apps:
  - id: github
    name: GitHub
    description: Repos, issues and pull requests as you
    credentialType: OAUTH
    mcpServers: [github]
    oauth:
      authorizeURL: https://github.com/login/oauth/authorize
      tokenURL: https://github.com/login/oauth/access_token
      scopes: [repo, read:org]
      pkce: true
    test:
      url: https://api.github.com/user
      accountField: login
      scopesHeader: X-OAuth-Scopes
  - id: grafana
    name: Grafana
    credentialType: TOKEN
    mcpServers: [grafana]
    test: {url: "https://grafana.example/api/user", accountField: login}
`

func TestParseCatalog(t *testing.T) {
	c, err := ParseCatalog([]byte(githubYAML))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Apps(); len(got) != 2 || got[0].ID != "github" || got[1].ID != "grafana" {
		t.Fatalf("apps = %+v", got)
	}
	if a, ok := c.ForServer("grafana"); !ok || a.ID != "grafana" || a.Header("t") != "Bearer t" {
		t.Errorf("ForServer = %+v %v", a, ok)
	}
	if _, ok := c.ForServer("nope"); ok {
		t.Error("unknown server resolved")
	}
	if e, err := ParseCatalog(nil); err != nil || len(e.Apps()) != 0 {
		t.Errorf("empty catalog: %v", err)
	}
}

func TestParseCatalogErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"bad id":         {`apps: [{id: GitHub, credentialType: TOKEN, mcpServers: [a], test: {url: "https://x"}}]`, "id"},
		"bad type":       {`apps: [{id: a, credentialType: BASIC, mcpServers: [a], test: {url: "https://x"}}]`, "credentialType"},
		"no servers":     {`apps: [{id: a, credentialType: TOKEN, test: {url: "https://x"}}]`, "mcpServers"},
		"oauth missing":  {`apps: [{id: a, credentialType: OAUTH, mcpServers: [a], test: {url: "https://x"}}]`, "oauth is required"},
		"oauth on token": {`apps: [{id: a, credentialType: TOKEN, mcpServers: [a], oauth: {authorizeURL: "https://x", tokenURL: "https://x"}, test: {url: "https://x"}}]`, "not allowed"},
		"bad test url":   {`apps: [{id: a, credentialType: TOKEN, mcpServers: [a], test: {url: "ftp://x"}}]`, "test.url"},
		"dup app":        {`apps: [{id: a, credentialType: TOKEN, mcpServers: [a], test: {url: "https://x"}}, {id: a, credentialType: TOKEN, mcpServers: [b], test: {url: "https://x"}}]`, "duplicate"},
		"shared server":  {`apps: [{id: a, credentialType: TOKEN, mcpServers: [s], test: {url: "https://x"}}, {id: b, credentialType: TOKEN, mcpServers: [s], test: {url: "https://x"}}]`, "both"},
		"unknown field":  {`apps: [{id: a, credentialType: TOKEN, mcpServers: [a], test: {url: "https://x"}, client_secret: x}]`, "client_secret"},
	} {
		if _, err := ParseCatalog([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestCrossCheck(t *testing.T) {
	c, _ := ParseCatalog([]byte(githubYAML))
	if got := c.CrossCheck(map[string]string{"github": "user", "grafana": "user", "echo": "agent"}); len(got) != 0 {
		t.Errorf("consistent config reported %v", got)
	}
	got := strings.Join(c.CrossCheck(map[string]string{"github": "agent", "other": "user"}), "\n")
	for _, want := range []string{`"github" is in "agent"`, `"grafana" does not exist`, `"other" is in user credential mode`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}
