// Package access computes the Access tab: the models, MCP servers, and agents
// and teams a user may use, derived from the same AgentGateway policies the
// gateway enforces — never a separate mapping. It reads the policies with a
// dynamic client, evaluates their CEL authorization rules with cel-go against
// a synthetic JWT carrying the user's Keycloak roles, and reports which role
// grants each item.
//
// ListAccess is a plain method, not a Connect handler: only one ProfileService
// may be registered, and T05/T33 own its handler. Their handler delegates
// ProfileService.ListAccess to Service.ListAccess (see module.go for wiring).
package access

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"time"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

// Identity returns the calling user's Keycloak roles (one flat list; T05
// builds it from auth.FromContext). ok is false when nobody is signed in.
type Identity func(ctx context.Context) (roles []string, ok bool)

// CatalogAgent is one agent or team from the catalog. Info carries the display
// fields (kind, description, icon); it may be nil, and then only the name is
// shown. T10 builds the real catalog; Access only needs namespace/name plus
// whatever display info is available.
type CatalogAgent struct {
	Namespace string // controller namespace; empty means DefaultAgentNamespace
	Name      string
	Info      *harnessv1.Agent
}

// AgentLister is the agent/team catalog (T10 provides it; tests stub it).
type AgentLister interface {
	ListAgents(ctx context.Context) ([]CatalogAgent, error)
}

// DefaultAgentNamespace is the controller's watch namespace; catalog entries
// without one are assumed to live there.
const DefaultAgentNamespace = "ai-agents"

const (
	defaultPageSize = 50
	maxPageSize     = 500
	defaultCacheTTL = 30 * time.Second
)

// Service answers ListAccess from cached, CEL-compiled gateway policies.
type Service struct {
	identity    Identity
	clientRoles ClientRoles
	agents      AgentLister
	cache       *policyCache
	logger      *slog.Logger
}

// ClientRoles returns the caller's client roles by client (the JWT's resource_access), for the clients the
// gateway policies reference, typically only "agentgateway". With it, realm roles and client roles are told
// apart exactly as the gateway reads them; without it Identity's flat list stands in for both.
type ClientRoles func(ctx context.Context) map[string][]string

// Option configures a Service.
type Option func(*serviceConfig)

type serviceConfig struct {
	clientRoles ClientRoles
	agents      AgentLister
	ttl         time.Duration
	logger      *slog.Logger
	reader      PolicyReader // overrides the reader built by RegisterAccess
}

// WithClientRoles supplies the caller's client roles (resource_access) next to Identity's realm roles.
func WithClientRoles(f ClientRoles) Option { return func(c *serviceConfig) { c.clientRoles = f } }

// WithAgentLister sets the agent/team catalog (T10). Without it the agents
// and teams category is empty.
func WithAgentLister(a AgentLister) Option { return func(c *serviceConfig) { c.agents = a } }

// WithCacheTTL sets how long a parsed policy snapshot is reused.
func WithCacheTTL(ttl time.Duration) Option { return func(c *serviceConfig) { c.ttl = ttl } }

// WithLogger sets the logger; nil means slog.Default().
func WithLogger(l *slog.Logger) Option { return func(c *serviceConfig) { c.logger = l } }

// WithPolicyReader overrides the policy source (tests use a fake dynamic
// client through ClusterReader).
func WithPolicyReader(r PolicyReader) Option { return func(c *serviceConfig) { c.reader = r } }

// NewService builds the Access service. identity is required; reader supplies
// the gateway policies (RegisterAccess builds a ClusterReader).
func NewService(reader PolicyReader, identity Identity, opts ...Option) (*Service, error) {
	if identity == nil {
		return nil, errors.New("access: identity func is required")
	}
	cfg := serviceConfig{ttl: defaultCacheTTL}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.reader != nil {
		reader = cfg.reader
	}
	if reader == nil {
		return nil, errors.New("access: policy reader is required")
	}
	if cfg.logger == nil {
		cfg.logger = slog.Default()
	}
	return &Service{
		identity:    identity,
		clientRoles: cfg.clientRoles,
		agents:      cfg.agents,
		cache:       &policyCache{reader: reader, ttl: cfg.ttl, logger: cfg.logger},
		logger:      cfg.logger,
	}, nil
}

// Readiness reports whether the gateway policies can be read and parsed.
func (s *Service) Readiness(ctx context.Context) error {
	_, err := s.cache.get(ctx)
	return err
}

// ListAccess computes the caller's grants. It is the delegation target for
// ProfileService.ListAccess (T05/T33): same request/response types, plain
// method. Only allowed items are returned; items whose policies cannot be
// parsed or evaluated are returned with unknown_reason set.
func (s *Service) ListAccess(ctx context.Context, req *harnessv1.ListAccessRequest) (*harnessv1.ListAccessResponse, error) {
	roles, ok := s.identity(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign-in required"))
	}
	snap, err := s.cache.get(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	rs := roleSet{realm: roles}
	if s.clientRoles != nil {
		if rs.clients = s.clientRoles(ctx); rs.clients == nil {
			rs.clients = map[string][]string{}
		}
	}
	entries := s.entries(ctx, snap, rs)
	if req.GetKind() != harnessv1.AccessKind_ACCESS_KIND_UNSPECIFIED {
		filtered := entries[:0]
		for _, e := range entries {
			if e.GetKind() == req.GetKind() {
				filtered = append(filtered, e)
			}
		}
		entries = filtered
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].GetKind() != entries[j].GetKind() {
			return entries[i].GetKind() < entries[j].GetKind()
		}
		return entries[i].GetId() < entries[j].GetId()
	})

	size := int(req.GetPageSize())
	if size <= 0 {
		size = defaultPageSize
	}
	if size > maxPageSize {
		size = maxPageSize
	}
	offset := 0
	if tok := req.GetPageToken(); tok != "" {
		offset, err = strconv.Atoi(tok)
		if err != nil || offset < 0 || offset > len(entries) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid page token %q", tok))
		}
	}
	end := offset + size
	next := ""
	if end < len(entries) {
		next = strconv.Itoa(end)
	} else {
		end = len(entries)
	}
	sortedRoles := append([]string(nil), roles...)
	sort.Strings(sortedRoles)
	return &harnessv1.ListAccessResponse{
		Entries:       entries[offset:end],
		NextPageToken: next,
		Roles:         sortedRoles,
	}, nil
}

// CredentialModes returns each MCP server's credential mode ("agent" or "user") as the gateway policies
// define it; servers whose mode cannot be derived are left out. T25 cross-checks the connected apps catalog
// against it and refuses hook calls for servers that are not in user mode.
func (s *Service) CredentialModes(ctx context.Context) (map[string]string, error) {
	snap, err := s.cache.get(ctx)
	if err != nil {
		return nil, err
	}
	modes := make(map[string]string, len(snap.mcps))
	for _, m := range snap.mcps {
		if m.credentialMode != "" {
			modes[m.target] = m.credentialMode
		}
	}
	return modes, nil
}

// entries evaluates every item for the user. Denied items are dropped;
// unknown items keep their reason so the UI can show them as unknown.
func (s *Service) entries(ctx context.Context, snap *snapshot, roles roleSet) []*harnessv1.AccessEntry {
	var entries []*harnessv1.AccessEntry
	add := func(kind harnessv1.AccessKind, id string, d decision, fill func(*harnessv1.AccessEntry)) {
		if d.unknown == "" && !d.allowed {
			return
		}
		e := &harnessv1.AccessEntry{
			Kind:          kind,
			Id:            id,
			DisplayName:   id,
			GrantingRoles: d.granting,
			UnknownReason: d.unknown,
		}
		fill(e)
		entries = append(entries, e)
	}

	// modelAllowed holds the gateway's verdict per known model; unknown verdicts are left out so an agent is never
	// flagged for a policy that could not be evaluated.
	modelAllowed := map[string]bool{}
	for _, m := range snap.models {
		d := decideSet(m.rules.allow, m.rules.deny, itemContext{path: "/v1/chat/completions", model: m.name}, roles)
		if m.rules.err != "" {
			d = decision{unknown: m.rules.err}
		}
		if d.unknown == "" {
			modelAllowed[m.name] = d.allowed
		}
		provider := m.provider
		add(harnessv1.AccessKind_ACCESS_KIND_MODEL, m.name, d, func(e *harnessv1.AccessEntry) {
			e.Model = &harnessv1.Model{Id: m.name, DisplayName: m.name, Route: "agentgateway / " + provider}
		})
	}
	for _, m := range snap.mcps {
		d := decideSet(m.rules.allow, m.rules.deny, itemContext{target: m.target}, roles)
		if m.rules.err != "" {
			d = decision{unknown: m.rules.err}
		}
		mode := m.credentialMode
		add(harnessv1.AccessKind_ACCESS_KIND_MCP_SERVER, m.target, d, func(e *harnessv1.AccessEntry) {
			e.McpServer = &harnessv1.McpServer{Id: m.target, Name: m.target, CredentialMode: mode}
		})
	}

	if s.agents == nil {
		return entries // T10 catalog not wired yet: models and MCP only.
	}
	agents, err := s.agents.ListAgents(ctx)
	if err != nil {
		s.logger.Warn("access: agent catalog unavailable, skipping agents and teams", "error", err)
		return entries
	}
	for _, a := range agents {
		ns := a.Namespace
		if ns == "" {
			ns = DefaultAgentNamespace
		}
		var d decision
		if !snap.a2aFound {
			d = decision{unknown: "no A2A route found in the gateway configuration"}
		} else {
			d = decideSet(snap.a2aRules.allow, snap.a2aRules.deny, itemContext{path: "/agents/" + ns + "/" + a.Name}, roles)
			if snap.a2aRules.err != "" {
				d = decision{unknown: snap.a2aRules.err}
			}
		}
		info := a.Info
		var unavailable []string
		if d.allowed {
			unavailable = unavailableModels(a, agents, modelAllowed)
		}
		add(harnessv1.AccessKind_ACCESS_KIND_AGENT, a.Name, d, func(e *harnessv1.AccessEntry) {
			e.UnavailableModelIds = unavailable
			if info != nil {
				e.Agent = info
				if info.GetDisplayName() != "" {
					e.DisplayName = info.GetDisplayName()
				}
			} else {
				e.Agent = &harnessv1.Agent{Name: a.Name, DisplayName: a.Name}
			}
		})
	}
	return entries
}

// unavailableModels lists the models an agent (or, for a team, its members) calls that the user's token is refused
// on. Agents call models with the caller's token (S8), so being allowed to call the agent is not enough.
func unavailableModels(a CatalogAgent, all []CatalogAgent, allowed map[string]bool) []string {
	var wanted []string
	if a.Info != nil {
		wanted = append(wanted, a.Info.GetModelId())
		for _, member := range a.Info.GetMemberNames() {
			for _, other := range all {
				if other.Name == member && other.Info != nil {
					wanted = append(wanted, other.Info.GetModelId())
				}
			}
		}
	}
	var out []string
	for _, id := range wanted {
		if ok, known := allowed[id]; id != "" && known && !ok && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
