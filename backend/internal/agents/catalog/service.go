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

// Service implements AgentService.ListAgents. The other AgentService RPCs stay unimplemented through the embedded
// handler so T17 (models, MCP servers) and T28 (changes) can take them over by embedding or wrapping this type.
type Service struct {
	harnessv1connect.UnimplementedAgentServiceHandler
	catalog              *Catalog
	tokens               a2a.TokenSource
	open                 bool
	attachmentsAvailable func() bool
}

// NewService serves the catalog. tokens yields the caller's gateway token from the request context
// (T05: auth.AccessToken); with it ListAgents refuses unauthenticated calls and fetches cards as the caller.
// Without it the service answers only when open is true (development), listing resources without cards.
func NewService(c *Catalog, tokens a2a.TokenSource, open bool) *Service {
	return &Service{catalog: c, tokens: tokens, open: open}
}

// ListAgents returns teams first, then agents, each by name.
func (s *Service) ListAgents(ctx context.Context, req *connect.Request[harnessv1.ListAgentsRequest]) (*connect.Response[harnessv1.ListAgentsResponse], error) {
	tokens := s.tokens
	switch {
	case tokens != nil:
		if _, err := tokens(ctx); err != nil {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("sign in required"))
		}
	case !s.open:
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication is not configured"))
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
	offset = min(offset, len(entries))
	end := min(offset+size, len(entries))
	resp := &harnessv1.ListAgentsResponse{AttachmentsAvailable: s.attachmentsAvailable != nil && s.attachmentsAvailable()}
	for _, e := range entries[offset:end] {
		resp.Agents = append(resp.Agents, e.Proto())
	}
	if end < len(entries) {
		resp.NextPageToken = strconv.Itoa(end)
	}
	return connect.NewResponse(resp), nil
}
