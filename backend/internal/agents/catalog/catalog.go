// Package catalog lists the agents and teams a user can chat with.
//
// Everything about an agent that Kagent's card does not carry (kind, members, tools, icon, readiness) is read
// from the Kagent Agent resources through the Kubernetes API (S4); the card, fetched through AgentGateway,
// adds the accepted input modes and proves the agent is reachable. An agent whose card cannot be fetched
// still appears, marked degraded.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/a2aproject/a2a-go/v2/a2a"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"golang.org/x/sync/errgroup"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// Metadata conventions on Agent resources (S4). T27's templates stamp them; Kagent ignores them.
const (
	AnnotationKind        = "harness.mirceanton.com/kind"                // agent | team
	AnnotationTeamMembers = "harness.mirceanton.com/team-members"        // JSON [{"namespace","name"}]
	AnnotationHidden      = "harness.mirceanton.com/hidden-from-catalog" // "true" hides the agent (the generic chat agent)
	AnnotationDisplayName = "harness.mirceanton.com/display-name"        // optional; otherwise derived from the name
	AnnotationIconURL     = "harness.mirceanton.com/icon-url"            // read by T12, not here
	Group                 = "api.kagent.dev"
	Version               = "v1alpha3"
)

// Status values reported in Agent.status.
const (
	StatusReady    = "ready"     // Ready condition true for the current generation and the card is reachable
	StatusDegraded = "degraded"  // Ready, but the card could not be fetched through the gateway
	StatusNotReady = "not_ready" // the Agent resource is not Ready yet (or its status is stale)
)

var (
	agentsGVR     = schema.GroupVersionResource{Group: Group, Version: Version, Resource: "agents"}
	mcpServersGVR = schema.GroupVersionResource{Group: Group, Version: Version, Resource: "remotemcpservers"}
	modelsGVR     = schema.GroupVersionResource{Group: Group, Version: Version, Resource: "modelconfigs"}
)

// gatewayPath is where AgentGateway serves an MCP server: https://<mcp-gw>/mcp/<server>.
const gatewayPath = "/mcp/"

// Entry is one catalog item.
type Entry struct {
	Ref               a2a.AgentRef
	Name              string // catalog name: the resource name; stable identifier used by chats
	DisplayName       string
	Description       string
	Kind              harnessv1.AgentKind
	IconURL           string
	AnnotationIconURL string // harness.mirceanton.com/icon-url; the icon source T12 serves
	Status            string
	Ready             bool
	Tools             []*harnessv1.ToolSelection
	MCPServerIDs      []string
	// UserMCPServers names the gateway MCP servers (the /mcp/<server> path) the agent calls with the caller's own
	// token (RemoteMCPServer.spec.tokenPassthrough, S7). A team lists its members' too. The pre-flight check maps
	// them to connected apps; servers no app serves (a passthrough utils) are ignored there.
	UserMCPServers []string
	Members        []string
	Teams          []string
	AcceptedInput  []string
	// ModelConfig is the name of the Agent's ModelConfig and ModelID its spec.model (empty when unreadable).
	ModelConfig string
	ModelID     string
	// Generation is metadata.generation of the Agent; Conditions are its status conditions (T28 tracks rollouts).
	Generation int64
	Conditions []Condition
	// AppManaged is true when the Agent carries the label the app's templates stamp (app.kubernetes.io/part-of=harness).
	AppManaged bool
}

// Condition is one status condition of the Agent resource.
type Condition struct{ Type, Status, Reason, Message string }

// LabelPartOf and PartOfHarness mark the resources the app's templates render.
const (
	LabelPartOf   = "app.kubernetes.io/part-of"
	PartOfHarness = "harness"
)

// CardFetcher reads an agent card through the gateway (a2a.Gateway implements it).
type CardFetcher interface {
	FetchCard(ctx context.Context, ref a2a.AgentRef, tokens a2a.TokenSource) (*sdk.AgentCard, error)
}

// Config tunes the catalog.
type Config struct {
	Namespaces []string
	// CardTTL is how long a fetched card is reused (default 60s). A failed fetch is remembered for a tenth of it.
	CardTTL time.Duration
	// ListTTL is how long the Agent resource list is reused (default 5s).
	ListTTL time.Duration
	Logger  *slog.Logger
	Now     func() time.Time
}

// Catalog reads agents from the cluster and cards from the gateway.
type Catalog struct {
	dyn   dynamic.Interface
	cards CardFetcher
	cfg   Config

	mu       sync.Mutex
	list     []*unstructured.Unstructured
	listedAt time.Time
	cache    map[a2a.AgentRef]cached

	// passthrough maps namespace/name of each tokenPassthrough RemoteMCPServer to its gateway server name. It is
	// read with the Agent list, so one cache interval covers both.
	passthrough map[string]string
	models      map[string]string // namespace/name of each ModelConfig -> spec.model
	serversErr  bool              // the last read failed; logged once per outage
}

type cached struct {
	card *sdk.AgentCard
	at   time.Time
	ok   bool
}

// New creates a catalog. cards may be nil, in which case every agent is listed without card data.
func New(dyn dynamic.Interface, cards CardFetcher, cfg Config) *Catalog {
	if len(cfg.Namespaces) == 0 {
		cfg.Namespaces = []string{"ai-agents"}
	}
	if cfg.CardTTL <= 0 {
		cfg.CardTTL = time.Minute
	}
	if cfg.ListTTL <= 0 {
		cfg.ListTTL = 5 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Catalog{dyn: dyn, cards: cards, cfg: cfg, cache: map[a2a.AgentRef]cached{}}
}

// ErrNotFound means no visible agent has the name.
var ErrNotFound = errors.New("catalog: agent not found")

// List returns visible agents, teams first, each group by name. tokens authenticates the card fetches; a nil
// source skips them.
func (c *Catalog) List(ctx context.Context, tokens a2a.TokenSource) ([]Entry, error) {
	objs, err := c.agents(ctx)
	if err != nil {
		return nil, err
	}
	entries := c.build(objs)
	if c.cards != nil && tokens != nil {
		c.attachCards(ctx, entries, tokens)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if (entries[i].Kind == harnessv1.AgentKind_AGENT_KIND_TEAM) != (entries[j].Kind == harnessv1.AgentKind_AGENT_KIND_TEAM) {
			return entries[i].Kind == harnessv1.AgentKind_AGENT_KIND_TEAM
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// Lookup finds one visible agent by catalog name without fetching its card; chats use it to resolve the
// Kagent namespace/name and to check the target is a real agent or team.
func (c *Catalog) Lookup(ctx context.Context, name string) (Entry, error) {
	objs, err := c.agents(ctx)
	if err != nil {
		return Entry{}, err
	}
	for _, e := range c.build(objs) {
		if e.Name == name {
			return e, nil
		}
	}
	return Entry{}, ErrNotFound
}

// LookupWithCard resolves one target and fills its advertised input modes as the caller.
func (c *Catalog) LookupWithCard(ctx context.Context, name string, token a2a.TokenSource) (Entry, error) {
	entry, err := c.Lookup(ctx, name)
	if err != nil || c.cards == nil || token == nil {
		return entry, err
	}
	entries := []Entry{entry}
	c.attachCards(ctx, entries, token)
	return entries[0], nil
}

// AcceptsFiles reports whether the card advertises an input mode other than text or text/plain.
func (e Entry) AcceptsFiles() bool {
	for _, mode := range e.AcceptedInput {
		switch strings.ToLower(strings.TrimSpace(mode)) {
		case "", "text", "text/plain":
		default:
			return true
		}
	}
	return false
}

func (c *Catalog) agents(ctx context.Context) ([]*unstructured.Unstructured, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list != nil && c.cfg.Now().Sub(c.listedAt) < c.cfg.ListTTL {
		return c.list, nil
	}
	var all []*unstructured.Unstructured
	for _, ns := range c.cfg.Namespaces {
		l, err := c.dyn.Resource(agentsGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("list agents in %s: %w", ns, err)
		}
		for i := range l.Items {
			all = append(all, &l.Items[i])
		}
	}
	c.list, c.listedAt = all, c.cfg.Now()
	c.passthrough = c.readPassthrough(ctx)
	c.models = c.readModels(ctx)
	return all, nil
}

// readPassthrough lists the RemoteMCPServers that forward the caller's token. A failure (the harness may lack
// the RBAC, or the CRD is older) is logged once and treated as none: the pre-flight check is then skipped and the
// gateway's FailClosed hook still refuses an unconnected user.
func (c *Catalog) readPassthrough(ctx context.Context) map[string]string {
	out := map[string]string{}
	failed := false
	for _, ns := range c.cfg.Namespaces {
		l, err := c.dyn.Resource(mcpServersGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			failed = true
			if !c.serversErr {
				c.cfg.Logger.Warn("cannot list RemoteMCPServers; the connected-apps pre-flight check is off", "namespace", ns, "error", err)
			}
			continue
		}
		for i := range l.Items {
			o := &l.Items[i]
			if on, _, _ := unstructured.NestedBool(o.Object, "spec", "tokenPassthrough"); !on {
				continue
			}
			rawURL, _, _ := unstructured.NestedString(o.Object, "spec", "url")
			if server := gatewayServer(rawURL); server != "" {
				out[o.GetNamespace()+"/"+o.GetName()] = server
			}
		}
	}
	c.serversErr = failed
	return out
}

// readModels maps each ModelConfig to its model id; a failed read leaves the ids empty.
func (c *Catalog) readModels(ctx context.Context) map[string]string {
	out := map[string]string{}
	for _, ns := range c.cfg.Namespaces {
		l, err := c.dyn.Resource(modelsGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			c.cfg.Logger.Debug("cannot list ModelConfigs", "namespace", ns, "error", err)
			continue
		}
		for i := range l.Items {
			model, _, _ := unstructured.NestedString(l.Items[i].Object, "spec", "model")
			out[l.Items[i].GetNamespace()+"/"+l.Items[i].GetName()] = model
		}
	}
	return out
}

// gatewayServer extracts <server> from a .../mcp/<server> URL; "" for anything else.
func gatewayServer(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(u.Path, gatewayPath)
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return ""
	}
	return rest
}

type member struct{ Namespace, Name string }

func (c *Catalog) build(objs []*unstructured.Unstructured) []Entry {
	c.mu.Lock()
	passthrough, models := c.passthrough, c.models
	c.mu.Unlock()
	type parsed struct {
		entry   Entry
		members []member
	}
	var all []parsed
	seen := map[string]bool{}
	for _, o := range objs {
		if hidden(o) {
			continue
		}
		if seen[o.GetName()] {
			c.cfg.Logger.Warn("duplicate agent name across namespaces; keeping the first", "name", o.GetName(), "namespace", o.GetNamespace())
			continue
		}
		seen[o.GetName()] = true
		e, members := parse(o, passthrough, models)
		all = append(all, parsed{e, members})
	}
	teamsOf := map[a2a.AgentRef][]string{}
	for _, p := range all {
		if p.entry.Kind != harnessv1.AgentKind_AGENT_KIND_TEAM {
			continue
		}
		for _, m := range p.members {
			ref := a2a.AgentRef{Namespace: m.Namespace, Name: m.Name}
			teamsOf[ref] = append(teamsOf[ref], p.entry.Name)
		}
	}
	own := map[a2a.AgentRef][]string{}
	for _, p := range all {
		own[p.entry.Ref] = p.entry.UserMCPServers
	}
	entries := make([]Entry, 0, len(all))
	for _, p := range all {
		p.entry.Teams = teamsOf[p.entry.Ref]
		sort.Strings(p.entry.Teams)
		// A team's members run with the same caller token, so their user-mode servers are the team's too.
		for _, m := range p.members {
			for _, s := range own[a2a.AgentRef{Namespace: m.Namespace, Name: m.Name}] {
				p.entry.UserMCPServers = appendUnique(p.entry.UserMCPServers, s)
			}
		}
		sort.Strings(p.entry.UserMCPServers)
		entries = append(entries, p.entry)
	}
	return entries
}

func hidden(o *unstructured.Unstructured) bool {
	return o.GetAnnotations()[AnnotationHidden] == "true" || o.GetLabels()[AnnotationHidden] == "true"
}

func parse(o *unstructured.Unstructured, passthrough, models map[string]string) (Entry, []member) {
	name, ns := o.GetName(), o.GetNamespace()
	e := Entry{Ref: a2a.AgentRef{Namespace: ns, Name: name}, Name: name, IconURL: "/api/agents/" + url.PathEscape(name) + "/icon",
		DisplayName: o.GetAnnotations()[AnnotationDisplayName], AnnotationIconURL: o.GetAnnotations()[AnnotationIconURL],
		AcceptedInput: []string{"text"}}
	if e.DisplayName == "" {
		e.DisplayName = titleCase(name)
	}
	e.Description, _, _ = unstructured.NestedString(o.Object, "spec", "template", "inline", "description")
	e.ModelConfig, _, _ = unstructured.NestedString(o.Object, "spec", "template", "inline", "modelConfig", "name")
	e.ModelID = models[ns+"/"+e.ModelConfig]
	e.Generation = o.GetGeneration()
	e.AppManaged = o.GetLabels()[LabelPartOf] == PartOfHarness
	conds, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok {
			e.Conditions = append(e.Conditions, Condition{Type: str(m["type"]), Status: str(m["status"]), Reason: str(m["reason"]), Message: str(m["message"])})
		}
	}
	e.Ready = ready(o)
	e.Status = StatusNotReady
	if e.Ready {
		e.Status = StatusReady
	}

	var members []member
	delegates := false
	bindings, _, _ := unstructured.NestedSlice(o.Object, "spec", "template", "inline", "tools")
	for _, b := range bindings {
		binding, _ := b.(map[string]any)
		if sub, ok := binding["subAgent"].(map[string]any); ok {
			delegates = true
			if n, _ := sub["name"].(string); n != "" {
				members = append(members, member{ns, n})
			}
			continue
		}
		mcp, ok := binding["mcp"].(map[string]any)
		if !ok {
			continue
		}
		server, _ := mcp["server"].(map[string]any)
		serverName, _ := server["name"].(string)
		tools := stringList(mcp["tools"])
		if contains(tools, "invoke_agent") {
			delegates = true // the controller's delegation tools make this agent a coordinator, not a tool user
			continue
		}
		e.MCPServerIDs = appendUnique(e.MCPServerIDs, serverName)
		if kind, _ := server["kind"].(string); kind == "" || kind == "RemoteMCPServer" {
			serverNS, _ := server["namespace"].(string)
			if serverNS == "" {
				serverNS = ns
			}
			if gw, ok := passthrough[serverNS+"/"+serverName]; ok {
				e.UserMCPServers = appendUnique(e.UserMCPServers, gw)
			}
		}
		e.Tools = addTools(e.Tools, serverName, tools)
	}
	members = append(members, teamMembers(o)...)
	switch o.GetAnnotations()[AnnotationKind] {
	case "team":
		e.Kind = harnessv1.AgentKind_AGENT_KIND_TEAM
	case "agent":
		e.Kind = harnessv1.AgentKind_AGENT_KIND_AGENT
	case "":
		e.Kind = harnessv1.AgentKind_AGENT_KIND_AGENT
		if delegates || len(members) > 0 {
			e.Kind = harnessv1.AgentKind_AGENT_KIND_TEAM
		}
	default:
		e.Kind = harnessv1.AgentKind_AGENT_KIND_AGENT
	}
	for _, m := range members {
		e.Members = appendUnique(e.Members, m.Name)
	}
	sort.Strings(e.Members)
	return e, members
}

func teamMembers(o *unstructured.Unstructured) []member {
	raw := o.GetAnnotations()[AnnotationTeamMembers]
	if raw == "" {
		return nil
	}
	var list []struct{ Namespace, Name string }
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	out := make([]member, 0, len(list))
	for _, m := range list {
		if m.Name == "" {
			continue
		}
		if m.Namespace == "" {
			m.Namespace = o.GetNamespace()
		}
		out = append(out, member{m.Namespace, m.Name})
	}
	return out
}

// ready follows S4: the Ready condition is true and describes the current spec (observedGeneration matches).
func ready(o *unstructured.Unstructured) bool {
	conds, _, _ := unstructured.NestedSlice(o.Object, "status", "conditions")
	observed, found, _ := unstructured.NestedInt64(o.Object, "status", "observedGeneration")
	for _, c := range conds {
		cond, _ := c.(map[string]any)
		if cond["type"] != "Ready" || cond["status"] != "True" {
			continue
		}
		if !found {
			if g, ok := cond["observedGeneration"].(int64); ok {
				observed, found = g, true
			}
		}
		return !found || observed == o.GetGeneration()
	}
	return false
}

func (c *Catalog) attachCards(ctx context.Context, entries []Entry, tokens a2a.TokenSource) {
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for i := range entries {
		e := &entries[i]
		if !e.Ready {
			continue
		}
		group.Go(func() error {
			card, ok := c.card(gctx, e.Ref, tokens)
			if !ok {
				e.Status = StatusDegraded
				return nil
			}
			if len(card.DefaultInputModes) > 0 {
				e.AcceptedInput = card.DefaultInputModes
			}
			if e.Description == "" {
				e.Description = card.Description
			}
			return nil
		})
	}
	_ = group.Wait()
}

// card returns the cached card, fetching when stale. ok is false when no card is known; a stale card is
// reused for the failed fetch's lifetime but still reported as not ok so the agent shows as degraded.
func (c *Catalog) card(ctx context.Context, ref a2a.AgentRef, tokens a2a.TokenSource) (*sdk.AgentCard, bool) {
	c.mu.Lock()
	hit, have := c.cache[ref]
	c.mu.Unlock()
	age := c.cfg.Now().Sub(hit.at)
	if have && ((hit.ok && age < c.cfg.CardTTL) || (!hit.ok && age < c.cfg.CardTTL/10)) {
		return hit.card, hit.ok
	}
	fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	card, err := c.cards.FetchCard(fctx, ref, tokens)
	if err != nil {
		// A refusal says something about this caller, not the agent: do not let it degrade the agent for others.
		if !callerSpecific(err) {
			c.mu.Lock()
			c.cache[ref] = cached{card: hit.card, at: c.cfg.Now(), ok: false}
			c.mu.Unlock()
		}
		c.cfg.Logger.Debug("agent card unavailable", "agent", ref.String(), "error", err)
		return nil, false
	}
	c.mu.Lock()
	c.cache[ref] = cached{card: card, at: c.cfg.Now(), ok: true}
	c.mu.Unlock()
	return card, true
}

func callerSpecific(err error) bool {
	return errors.Is(err, sdk.ErrUnauthenticated) || errors.Is(err, sdk.ErrUnauthorized) || errors.Is(err, a2a.ErrNoToken)
}

func str(v any) string { s, _ := v.(string); return s }

// Dynamic returns the Kubernetes client the catalog reads with, for modules that read related resources (T28).
func (c *Catalog) Dynamic() dynamic.Interface { return c.dyn }

// Namespaces returns the namespaces the catalog watches.
func (c *Catalog) Namespaces() []string { return append([]string(nil), c.cfg.Namespaces...) }

func titleCase(name string) string {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

func stringList(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func appendUnique(list []string, s string) []string {
	if s == "" || contains(list, s) {
		return list
	}
	return append(list, s)
}

// addTools merges a binding's tools into the per-server selection (a server may be bound twice, S3).
func addTools(sel []*harnessv1.ToolSelection, server string, tools []string) []*harnessv1.ToolSelection {
	for _, s := range sel {
		if s.GetServerId() == server {
			for _, t := range tools {
				if !contains(s.ToolNames, t) {
					s.ToolNames = append(s.ToolNames, t)
				}
			}
			return sel
		}
	}
	return append(sel, &harnessv1.ToolSelection{ServerId: server, ToolNames: tools})
}

// Proto converts an entry to the API message.
func (e Entry) Proto() *harnessv1.Agent {
	return &harnessv1.Agent{
		Name: e.Name, DisplayName: e.DisplayName, Kind: e.Kind, Description: e.Description, IconUrl: e.IconURL,
		Status: e.Status, McpServerIds: e.MCPServerIDs, MemberNames: e.Members, TeamNames: e.Teams,
		AcceptedInputTypes: e.AcceptedInput, Tools: e.Tools, AppManaged: e.AppManaged, ModelId: e.ModelID,
	}
}
