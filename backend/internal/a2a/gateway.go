// Package a2a is the harness's A2A v1.0 client for Kagent agents reached through AgentGateway.
//
// Findings from spikes S1 and S3 shape it: clients are built from the gateway URL plus
// /agents/{namespace}/{name} (never from the card's own, cluster-internal URL), every request carries
// the user's bearer token, A2A-Version: 1.0 and the Kagent HITL extension header, and pauses
// (input-required) arrive as task snapshots carrying a structured payload.
package a2a

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strings"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"github.com/mirceanton/a2a-harness/backend/internal/telemetry/usage"
)

const (
	// HITLExtension is Kagent's human-in-the-loop extension. It must accompany every send,
	// including resumes: without it a pause is prose only and cannot be answered (S3).
	HITLExtension = "https://kagent.dev/extensions/hitl/v1"
	// ProtocolVersion is the A2A version Kagent 1.0.x serves; it rejects anything else (S1).
	ProtocolVersion = "1.0"
	cardPath        = "/.well-known/agent-card.json"
)

// TokenSource returns the bearer token for one gateway request. It is called per request, so
// short-lived user tokens never need to be cached by this package. It matches the planned
// auth.AccessToken(ctx) for request-scoped callers and a per-user getter for background work.
type TokenSource func(ctx context.Context) (string, error)

// ErrNoToken means no access token is available for the user.
var ErrNoToken = errors.New("a2a: no access token available")

// AgentRef addresses one Kagent Agent.
type AgentRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

func (r AgentRef) String() string { return r.Namespace + "/" + r.Name }

// Gateway builds per-agent clients against AgentGateway's A2A listener.
type Gateway struct {
	base string
	http *http.Client
}

// GatewayOption customises a Gateway.
type GatewayOption func(*Gateway)

// WithTransport replaces the base round tripper, for tests.
func WithTransport(rt http.RoundTripper) GatewayOption {
	return func(g *Gateway) { g.http.Transport = rt }
}

// NewGateway validates the gateway base URL (for example https://a2a-gw.home.mirceanton.com).
func NewGateway(baseURL string, opts ...GatewayOption) (*Gateway, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("a2a: invalid gateway URL")
	}
	// No overall timeout: streams legitimately run for many minutes.
	g := &Gateway{base: u.String(), http: &http.Client{Transport: http.DefaultTransport}}
	for _, o := range opts {
		o(g)
	}
	return g, nil
}

// EndpointURL returns the JSON-RPC endpoint of an agent through the gateway.
func (g *Gateway) EndpointURL(ref AgentRef) string {
	return g.base + "/agents/" + url.PathEscape(ref.Namespace) + "/" + url.PathEscape(ref.Name)
}

// FetchCard reads the agent card through the gateway. The v2 resolver treats a URL with a path as
// the complete card URL, so the well-known suffix is added here (S1).
func (g *Gateway) FetchCard(ctx context.Context, ref AgentRef, tokens TokenSource) (*a2a.AgentCard, error) {
	card, err := agentcard.NewResolver(g.client(tokens, usage.Attribution{Agent: ref.Name})).Resolve(ctx, g.EndpointURL(ref)+cardPath)
	var status *agentcard.ErrStatusNotOK
	if errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusUnauthorized:
			return nil, fmt.Errorf("%w: card request refused", a2a.ErrUnauthenticated)
		case http.StatusForbidden:
			return nil, fmt.Errorf("%w: card request refused", a2a.ErrUnauthorized)
		}
	}
	return card, err
}

// Agent returns a client for one agent acting with the given token source.
func (g *Gateway) Agent(ref AgentRef, tokens TokenSource) *AgentClient {
	return g.agent(ref, tokens, usage.Attribution{Agent: ref.Name})
}

func (g *Gateway) agent(ref AgentRef, tokens TokenSource, attribution usage.Attribution) *AgentClient {
	return &AgentClient{ref: ref, gw: g, hc: g.client(tokens, attribution)}
}

func (g *Gateway) client(tokens TokenSource, attribution usage.Attribution) *http.Client {
	return &http.Client{Transport: &roundTripper{next: g.http.Transport, tokens: tokens, attribution: attribution}}
}

type roundTripper struct {
	next        http.RoundTripper
	tokens      TokenSource
	attribution usage.Attribution
}

func (rt *roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if rt.tokens != nil {
		tok, err := rt.tokens(r.Context())
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNoToken, err)
		}
		if tok == "" {
			return nil, ErrNoToken
		}
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	r.Header.Set(a2a.SvcParamVersion, ProtocolVersion)
	r.Header.Set(a2a.SvcParamExtensions, HITLExtension)
	r, span := usage.StartA2A(r, rt.attribution)
	defer span.End()
	resp, err := rt.next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		// The SDK folds every non-200 into one generic error; keep the status, headers and the start of the body so a
		// budget refusal can be told from a provider's throttling (IsBudgetLimit).
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		_ = resp.Body.Close()
		return nil, &StatusError{Status: resp.StatusCode, Header: resp.Header.Clone(), Body: string(body)}
	}
	return resp, nil
}

// StatusError is a gateway refusal the SDK cannot express (currently only 429).
type StatusError struct {
	Status int
	Header http.Header
	Body   string // the first 4 KiB
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("gateway answered %d %s", e.Status, http.StatusText(e.Status))
}

// AgentClient talks to one agent. It is cheap; build one per user and agent.
type AgentClient struct {
	ref AgentRef
	gw  *Gateway
	hc  *http.Client
}

// Ref reports which agent the client addresses.
func (c *AgentClient) Ref() AgentRef { return c.ref }

func (c *AgentClient) sdk(ctx context.Context) (*a2aclient.Client, error) {
	iface := a2a.NewAgentInterface(c.gw.EndpointURL(c.ref), a2a.TransportProtocolJSONRPC)
	iface.ProtocolVersion = ProtocolVersion
	return a2aclient.NewFromEndpoints(ctx, []*a2a.AgentInterface{iface}, a2aclient.WithJSONRPCTransport(c.hc))
}

// TaskRef identifies a task and the context it belongs to.
type TaskRef struct {
	TaskID    string
	ContextID string
}

// FileRef describes one attachment sent along with (or instead of) text in an A2A message.
type FileRef struct {
	Name        string
	ContentType string
	Bytes       []byte // inline bytes (for small files)
	URL         string // presigned URL (for large files)
}

// SendParams describes one message. Leave ContextID empty on a chat's first turn; Kagent assigns it.
type SendParams struct {
	ContextID string
	TaskID    string
	Text      string
	// MessageID makes retries idempotent for first sends (Kagent dedupes initial messages by id); generated when empty.
	MessageID string
	// Metadata is attached to the message; the HITL helpers use it for decisions.
	Metadata map[string]any
	// PushURL, with ReturnImmediately, registers a push-notification callback for the new task.
	PushURL           string
	ReturnImmediately bool
	// Files carries optional attachment file parts.
	Files []FileRef
}

func (p SendParams) request() *a2a.SendMessageRequest {
	var parts []*a2a.Part
	if p.Text != "" || len(p.Files) == 0 {
		parts = append(parts, a2a.NewTextPart(p.Text))
	}
	for _, f := range p.Files {
		var part *a2a.Part
		if f.Bytes != nil {
			part = a2a.NewRawPart(f.Bytes)
		} else if f.URL != "" {
			part = a2a.NewFileURLPart(a2a.URL(f.URL), f.ContentType)
		}
		if part != nil {
			part.Filename, part.MediaType = f.Name, f.ContentType
			parts = append(parts, part)
		}
	}
	msg := a2a.NewMessage(a2a.MessageRoleUser, parts...)
	if p.MessageID != "" {
		msg.ID = p.MessageID
	}
	msg.ContextID = p.ContextID
	msg.TaskID = a2a.TaskID(p.TaskID)
	msg.Extensions = []string{HITLExtension}
	msg.Metadata = p.Metadata
	req := &a2a.SendMessageRequest{Message: msg}
	if p.PushURL != "" || p.ReturnImmediately {
		req.Config = &a2a.SendMessageConfig{ReturnImmediately: p.ReturnImmediately}
		if p.PushURL != "" {
			req.Config.PushConfig = &a2a.PushConfig{URL: p.PushURL}
		}
	}
	return req
}

// Stream sends a message and yields the task's events until the stream ends (task finished or paused).
func (c *AgentClient) Stream(ctx context.Context, p SendParams) iter.Seq2[a2a.Event, error] {
	return c.events(ctx, func(cl *a2aclient.Client) iter.Seq2[a2a.Event, error] {
		return cl.SendStreamingMessage(ctx, p.request())
	})
}

// Send sends a message without streaming. With ReturnImmediately and a PushURL it starts a long task
// and returns its first snapshot.
func (c *AgentClient) Send(ctx context.Context, p SendParams) (a2a.SendMessageResult, error) {
	cl, err := c.sdk(ctx)
	if err != nil {
		return nil, err
	}
	return cl.SendMessage(ctx, p.request())
}

// GetTask reads the stored task, including a pending pause payload (Kagent keeps it with the task).
func (c *AgentClient) GetTask(ctx context.Context, taskID string) (*a2a.Task, error) {
	cl, err := c.sdk(ctx)
	if err != nil {
		return nil, err
	}
	return cl.GetTask(ctx, &a2a.GetTaskRequest{ID: a2a.TaskID(taskID)})
}

// Subscribe follows a running task: the current snapshot first, then live updates. A finished task
// yields just its final snapshot. There is no replay of missed events (S1).
func (c *AgentClient) Subscribe(ctx context.Context, taskID string) iter.Seq2[a2a.Event, error] {
	return c.events(ctx, func(cl *a2aclient.Client) iter.Seq2[a2a.Event, error] {
		return cl.SubscribeToTask(ctx, &a2a.SubscribeToTaskRequest{ID: a2a.TaskID(taskID)})
	})
}

// Cancel asks Kagent to cancel the task.
func (c *AgentClient) Cancel(ctx context.Context, taskID string) (*a2a.Task, error) {
	cl, err := c.sdk(ctx)
	if err != nil {
		return nil, err
	}
	return cl.CancelTask(ctx, &a2a.CancelTaskRequest{ID: a2a.TaskID(taskID)})
}

func (c *AgentClient) events(ctx context.Context, open func(*a2aclient.Client) iter.Seq2[a2a.Event, error]) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		cl, err := c.sdk(ctx)
		if err != nil {
			yield(nil, err)
			return
		}
		for ev, err := range open(cl) {
			if !yield(ev, err) || err != nil {
				return
			}
		}
	}
}
