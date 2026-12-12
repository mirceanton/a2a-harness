package credentials

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// CredentialType is how an app is connected.
type CredentialType string

const (
	TypeToken CredentialType = "TOKEN"
	TypeOAuth CredentialType = "OAUTH"
)

// App is one entry of the connected apps catalog.
type App struct {
	ID          string         `yaml:"id"`
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Type        CredentialType `yaml:"credentialType"`
	// MCPServers are the MCP servers (by their AgentGateway target name) that act as the user through this
	// app. One server belongs to one app.
	MCPServers []string `yaml:"mcpServers"`
	// AuthScheme prefixes the token in the Authorization header T25 injects; default "Bearer".
	AuthScheme string `yaml:"authScheme"`
	OAuth      *OAuth `yaml:"oauth"`
	Test       Test   `yaml:"test"`

	clientID, clientSecret string // from the environment, never from the catalog file
}

// OAuth is the authorization-code configuration of an OAUTH app.
type OAuth struct {
	AuthorizeURL string   `yaml:"authorizeURL"`
	TokenURL     string   `yaml:"tokenURL"`
	Scopes       []string `yaml:"scopes"`
	// PKCE adds an S256 code challenge. Turn it off only for providers that reject unknown parameters.
	PKCE bool `yaml:"pkce"`
}

// Test describes the request that proves a token still works.
type Test struct {
	URL string `yaml:"url"`
	// AccountField is the JSON field of the response naming the account (GitHub: login).
	AccountField string `yaml:"accountField"`
	// ScopesHeader is the response header listing the token's scopes (GitHub: X-OAuth-Scopes).
	ScopesHeader string            `yaml:"scopesHeader"`
	Headers      map[string]string `yaml:"headers"`
}

// Header is the Authorization header value for a token.
func (a App) Header(token string) string {
	if a.AuthScheme == "" {
		return "Bearer " + token
	}
	return a.AuthScheme + " " + token
}

// Catalog is the validated set of apps.
type Catalog struct {
	apps     []App
	byID     map[string]int
	byServer map[string]int
}

var appID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// ParseCatalog reads and validates the catalog YAML:
//
//	apps:
//	  - id: github
//	    name: GitHub
//	    credentialType: OAUTH            # or TOKEN
//	    mcpServers: [github]             # servers whose credential mode is "user"
//	    oauth: {authorizeURL, tokenURL, scopes, pkce}
//	    test: {url, accountField, scopesHeader, headers}
//
// An empty document is a valid, empty catalog.
func ParseCatalog(data []byte) (*Catalog, error) {
	var doc struct {
		Apps []App `yaml:"apps"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && err.Error() != "EOF" {
		return nil, fmt.Errorf("connected apps catalog: %w", err)
	}
	sort.SliceStable(doc.Apps, func(i, j int) bool { return doc.Apps[i].ID < doc.Apps[j].ID })
	c := &Catalog{byID: map[string]int{}, byServer: map[string]int{}}
	for i := range doc.Apps {
		a := &doc.Apps[i]
		if err := a.validate(); err != nil {
			return nil, fmt.Errorf("connected apps catalog: app %q: %w", a.ID, err)
		}
		if _, dup := c.byID[a.ID]; dup {
			return nil, fmt.Errorf("connected apps catalog: duplicate app %q", a.ID)
		}
		c.byID[a.ID] = i
		for _, s := range a.MCPServers {
			if other, dup := c.byServer[s]; dup {
				return nil, fmt.Errorf("connected apps catalog: MCP server %q is in both %q and %q", s, doc.Apps[other].ID, a.ID)
			}
			c.byServer[s] = i
		}
	}
	c.apps = doc.Apps
	return c, nil
}

func (a *App) validate() error {
	if !appID.MatchString(a.ID) {
		return fmt.Errorf("id %q must match %s", a.ID, appID)
	}
	if a.Name == "" {
		a.Name = a.ID
	}
	if a.Type != TypeToken && a.Type != TypeOAuth {
		return fmt.Errorf("%s: credentialType must be TOKEN or OAUTH", a.ID)
	}
	if len(a.MCPServers) == 0 {
		return fmt.Errorf("%s: mcpServers is required", a.ID)
	}
	seen := map[string]bool{}
	for _, s := range a.MCPServers {
		if s == "" || strings.ContainsAny(s, "/ \t\r\n") || seen[s] {
			return fmt.Errorf("%s: invalid or repeated MCP server %q", a.ID, s)
		}
		seen[s] = true
	}
	if strings.ContainsAny(a.AuthScheme, " \r\n") {
		return fmt.Errorf("%s: authScheme must be one word", a.ID)
	}
	if (a.Type == TypeOAuth) != (a.OAuth != nil) {
		return fmt.Errorf("%s: oauth is required for OAUTH apps and not allowed for TOKEN apps", a.ID)
	}
	if a.OAuth != nil {
		if err := httpURL(a.OAuth.AuthorizeURL); err != nil {
			return fmt.Errorf("%s: oauth.authorizeURL: %w", a.ID, err)
		}
		if err := httpURL(a.OAuth.TokenURL); err != nil {
			return fmt.Errorf("%s: oauth.tokenURL: %w", a.ID, err)
		}
	}
	if err := httpURL(a.Test.URL); err != nil {
		return fmt.Errorf("%s: test.url: %w", a.ID, err)
	}
	return nil
}

func httpURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("must be an http(s) URL")
	}
	return nil
}

// Apps returns the apps sorted by ID.
func (c *Catalog) Apps() []App { return append([]App(nil), c.apps...) }

// App looks an app up by ID.
func (c *Catalog) App(id string) (App, bool) {
	i, ok := c.byID[id]
	if !ok {
		return App{}, false
	}
	return c.apps[i], true
}

// ForServer returns the app that provides credentials to an MCP server.
func (c *Catalog) ForServer(server string) (App, bool) {
	i, ok := c.byServer[server]
	if !ok {
		return App{}, false
	}
	return c.apps[i], true
}

// CrossCheck compares the catalog with the MCP servers' credential modes read from Git-managed config (the
// access package's policy snapshot: server name to "agent" or "user"). The gateway config is the source of
// truth for the mode; the catalog is the source for which app serves a user-mode server. It reports servers
// named by the catalog that are not in user mode (or missing), and user-mode servers no app serves.
func (c *Catalog) CrossCheck(modes map[string]string) []string {
	var problems []string
	for _, a := range c.apps {
		for _, s := range a.MCPServers {
			switch mode, ok := modes[s]; {
			case !ok:
				problems = append(problems, fmt.Sprintf("app %s: MCP server %q does not exist in the gateway config", a.ID, s))
			case mode != "user":
				problems = append(problems, fmt.Sprintf("app %s: MCP server %q is in %q credential mode, not user", a.ID, s, mode))
			}
		}
	}
	for s, mode := range modes {
		if _, ok := c.byServer[s]; mode == "user" && !ok {
			problems = append(problems, fmt.Sprintf("MCP server %q is in user credential mode but no connected app serves it", s))
		}
	}
	sort.Strings(problems)
	return problems
}
