package catalog

import (
	"context"
	"errors"
	"strconv"

	"connectrpc.com/connect"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Pickers supplies the model and MCP server lists for the composer (T17: chats/generic). Lists are small, so they
// are returned whole.
type Pickers interface {
	Models(ctx context.Context) []*harnessv1.Model
	McpServers(ctx context.Context) []*harnessv1.McpServer
}

// Changes is the part of AgentService that creates and tracks agent changes in Git (T28: backend/internal/agents).
// ListAgents passes its result through Overlay, so agents with an open PR and PRs for agents that do not exist yet
// appear in the list.
type Changes interface {
	// Overlay adds the app's change state to the listed agents and appends the agents that exist only as an open PR.
	Overlay(ctx context.Context, agents []*harnessv1.Agent) ([]*harnessv1.Agent, error)
	// McpCatalog lists the cluster's MCP servers and tools for building an agent.
	McpCatalog(ctx context.Context) ([]*harnessv1.McpServer, error)
	ListCredentialReferences(context.Context, *connect.Request[harnessv1.ListCredentialReferencesRequest]) (*connect.Response[harnessv1.ListCredentialReferencesResponse], error)
	PreviewAgentChange(context.Context, *connect.Request[harnessv1.PreviewAgentChangeRequest]) (*connect.Response[harnessv1.PreviewAgentChangeResponse], error)
	OpenAgentChange(context.Context, *connect.Request[harnessv1.OpenAgentChangeRequest]) (*connect.Response[harnessv1.OpenAgentChangeResponse], error)
	GetAgentChange(context.Context, *connect.Request[harnessv1.GetAgentChangeRequest]) (*connect.Response[harnessv1.GetAgentChangeResponse], error)
	GetAgentDefinition(context.Context, *connect.Request[harnessv1.GetAgentDefinitionRequest]) (*connect.Response[harnessv1.GetAgentDefinitionResponse], error)
}

// Service implements AgentService.ListAgents, and ListModels and ListMcpServers when given Pickers. The other
// AgentService RPCs stay unimplemented through the embedded handler so T28 (changes) can take them over.
type Service struct {
	harnessv1connect.UnimplementedAgentServiceHandler
	catalog              *Catalog
	tokens               a2a.TokenSource
	open                 bool
	attachmentsAvailable func() bool
	pickers              Pickers
	changes              func() Changes
}

func (s *Service) changeService() Changes {
	if s.changes == nil {
		return nil
	}
	return s.changes()
}

// NewService serves the catalog. tokens yields the caller's gateway token from the request context
// (T05: auth.AccessToken); with it ListAgents refuses unauthenticated calls and fetches cards as the caller.
// Without it the service answers only when open is true (development), listing resources without cards.
func NewService(c *Catalog, tokens a2a.TokenSource, open bool) *Service {
	return &Service{catalog: c, tokens: tokens, open: open}
}

// authenticate refuses callers without a session (unless the service is open for development).
func (s *Service) authenticate(ctx context.Context) error {
	switch {
	case s.tokens != nil:
		if _, err := s.tokens(ctx); err != nil {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
		}
	case !s.open:
		return connect.NewError(connect.CodeUnauthenticated, errors.New("authentication is not configured"))
	}
	return nil
}

// ListModels returns the models the generic agent serves.
func (s *Service) ListModels(ctx context.Context, _ *connect.Request[harnessv1.ListModelsRequest]) (*connect.Response[harnessv1.ListModelsResponse], error) {
	if s.pickers == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("model chats are not configured"))
	}
	if err := s.authenticate(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&harnessv1.ListModelsResponse{Models: s.pickers.Models(ctx)}), nil
}

// ListMcpServers returns the MCP servers a model chat may use.
func (s *Service) ListMcpServers(ctx context.Context, req *connect.Request[harnessv1.ListMcpServersRequest]) (*connect.Response[harnessv1.ListMcpServersResponse], error) {
	if req.Msg.GetCatalog() {
		ch := s.changeService()
		if ch == nil {
			return nil, connect.NewError(connect.CodeUnimplemented, errors.New("agent management is not configured"))
		}
		if err := s.authenticate(ctx); err != nil {
			return nil, err
		}
		servers, err := ch.McpCatalog(ctx)
		if err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errors.New("the MCP catalog is temporarily unavailable"))
		}
		return connect.NewResponse(&harnessv1.ListMcpServersResponse{Servers: servers}), nil
	}
	if s.pickers == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("model chats are not configured"))
	}
	if err := s.authenticate(ctx); err != nil {
		return nil, err
	}
	return connect.NewResponse(&harnessv1.ListMcpServersResponse{Servers: s.pickers.McpServers(ctx)}), nil
}

// ListAgents returns teams first, then agents, each by name.
func (s *Service) ListAgents(ctx context.Context, req *connect.Request[harnessv1.ListAgentsRequest]) (*connect.Response[harnessv1.ListAgentsResponse], error) {
	tokens := s.tokens
	if err := s.authenticate(ctx); err != nil {
		return nil, err
	}
	offset := 0
	if tok := req.Msg.GetPageToken(); tok != "" {
		n, err := strconv.Atoi(tok)
		if err != nil || n < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token"))
		}
		offset = n
	}
	size := int(req.Msg.GetPageSize())
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)

	entries, err := s.catalog.List(ctx, tokens)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("agents are temporarily unavailable"))
	}
	list := make([]*harnessv1.Agent, 0, len(entries))
	for _, e := range entries {
		list = append(list, e.Proto())
	}
	if ch := s.changeService(); ch != nil {
		if overlaid, err := ch.Overlay(ctx, list); err == nil {
			list = overlaid
		}
	}
	offset = min(offset, len(list))
	end := min(offset+size, len(list))
	resp := &harnessv1.ListAgentsResponse{AttachmentsAvailable: s.attachmentsAvailable != nil && s.attachmentsAvailable()}
	resp.Agents = list[offset:end]
	if end < len(list) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return connect.NewResponse(resp), nil
}

// ListCredentialReferences lists the credential references that exist in Git.
func (s *Service) ListCredentialReferences(ctx context.Context, req *connect.Request[harnessv1.ListCredentialReferencesRequest]) (*connect.Response[harnessv1.ListCredentialReferencesResponse], error) {
	return delegate(ctx, s, req, Changes.ListCredentialReferences)
}

// PreviewAgentChange renders and checks a change without opening a PR.
func (s *Service) PreviewAgentChange(ctx context.Context, req *connect.Request[harnessv1.PreviewAgentChangeRequest]) (*connect.Response[harnessv1.PreviewAgentChangeResponse], error) {
	return delegate(ctx, s, req, Changes.PreviewAgentChange)
}

// OpenAgentChange opens the PR for a previewed change.
func (s *Service) OpenAgentChange(ctx context.Context, req *connect.Request[harnessv1.OpenAgentChangeRequest]) (*connect.Response[harnessv1.OpenAgentChangeResponse], error) {
	return delegate(ctx, s, req, Changes.OpenAgentChange)
}

// GetAgentChange returns the tracked state of one change.
func (s *Service) GetAgentChange(ctx context.Context, req *connect.Request[harnessv1.GetAgentChangeRequest]) (*connect.Response[harnessv1.GetAgentChangeResponse], error) {
	return delegate(ctx, s, req, Changes.GetAgentChange)
}

// GetAgentDefinition returns an agent or team's definition from Git.
func (s *Service) GetAgentDefinition(ctx context.Context, req *connect.Request[harnessv1.GetAgentDefinitionRequest]) (*connect.Response[harnessv1.GetAgentDefinitionResponse], error) {
	return delegate(ctx, s, req, Changes.GetAgentDefinition)
}

func delegate[Req, Resp any](ctx context.Context, s *Service, req *connect.Request[Req],
	call func(Changes, context.Context, *connect.Request[Req]) (*connect.Response[Resp], error)) (*connect.Response[Resp], error) {
	ch := s.changeService()
	if ch == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("agent management is not configured"))
	}
	if err := s.authenticate(ctx); err != nil {
		return nil, err
	}
	return call(ch, ctx, req)
}
