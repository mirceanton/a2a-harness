// Package chats implements ChatService: creating and listing chats, reading a consistent snapshot, sending
// messages and streaming a chat's durable events.
//
// Agent chats are served by the A2A tracker (T10); model chats are handed to a ModelChatSender that T17
// implements. Every lookup is scoped by owner and a chat that is not yours is NotFound, never PermissionDenied,
// so chat ids cannot be enumerated. Only CancelTurn lets an administrator act on someone else's chat.
package chats

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "time/tzdata" // IANA zones for ListChats even in images without /usr/share/zoneinfo

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/gen/harness/v1/harnessv1connect"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials/preflight"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	defaultPageSize = 30
	maxPageSize     = 100
	eventBatch      = 200
	maxRequestID    = 128
	maxMessageBytes = 64 << 10
)

// Identity is the authenticated caller. T05 provides it from the session.
type Identity struct {
	UserID  uuid.UUID
	IsAdmin bool
	// Token returns the caller's access token for calls to the gateway (T05: auth.AccessToken).
	Token func() (string, error)
}

// IdentityFunc resolves the caller from the request context; an error means unauthenticated.
type IdentityFunc func(ctx context.Context) (Identity, error)

// Agents resolves catalog names (catalog.Catalog implements it).
type Agents interface {
	Lookup(ctx context.Context, name string) (catalog.Entry, error)
	LookupWithCard(ctx context.Context, name string, token a2a.TokenSource) (catalog.Entry, error)
}

// Runner starts and cancels agent turns (a2a.Tracker implements it).
type Runner interface {
	Send(ctx context.Context, turn a2a.Turn) (*a2a.Run, error)
	Cancel(ctx context.Context, owner, thread uuid.UUID, token string) error
}

// ModelTurn is a message for a model chat.
type ModelTurn struct {
	Owner, Thread uuid.UUID
	Model         string
	MCPServers    []string
	Text          string
	Token         string
	// Files carries optional attachment file parts.
	Files []a2a.FileRef
}

// ModelChatSender serves model chats through the generic chat agent. T17 implements it; it must return once the
// turn is accepted and write its progress to chat_events, as the A2A tracker does for agents.
type ModelChatSender interface {
	SendModelTurn(ctx context.Context, turn ModelTurn) error
}

// ModelTargetValidator is optionally implemented by the ModelChatSender to refuse a model or MCP server outside
// its allowlist when a target is chosen (CreateChat, SendMessage).
type ModelTargetValidator interface {
	ValidateModelTarget(model string, mcpServers []string) error
}

// Connections reports which connected apps a turn needs and the user lacks (the credentials pre-flight check,
// preflight.Checker implements it). An error means "could not tell": the turn is sent and the gateway decides.
type Connections interface {
	Check(ctx context.Context, user uuid.UUID, servers []string) ([]preflight.Gap, error)
	Log(what string, err error)
}

// AttachmentResolver validates and resolves attachment IDs for delivery to agents.
type AttachmentResolver interface {
	Resolve(ctx context.Context, ownerID, threadID uuid.UUID, ids []uuid.UUID) ([]db.Attachment, []a2a.FileRef, error)
	Expired(ctx context.Context, ownerID, threadID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]bool, error)
}

// Config wires a Service.
type Config struct {
	Pool     *pgxpool.Pool
	Identity IdentityFunc
	// Agents and Runner are resolved per call because the modules that provide them register earlier but may be disabled.
	Agents func() Agents
	Runner func() Runner
	Models ModelChatSender
	// Attachments resolves and delivers uploaded files (T13).
	Attachments AttachmentResolver
	// Connections is the pre-flight "is every app this turn acts through connected?" check; nil skips it.
	Connections func() Connections
	Now         func() time.Time
	// Heartbeat is the idle interval of StreamChat keepalives (default 20s).
	Heartbeat time.Duration
}

// Service implements harness.v1.ChatService.
type Service struct {
	harnessv1connect.UnimplementedChatServiceHandler
	cfg Config
	q   *db.Queries
	hub *hub
}

// New creates the service around a shared event hub.
func New(cfg Config, hub *hub) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Heartbeat <= 0 {
		cfg.Heartbeat = 20 * time.Second
	}
	return &Service{cfg: cfg, q: db.New(cfg.Pool), hub: hub}
}

func (s *Service) who(ctx context.Context) (Identity, error) {
	if s.cfg.Identity == nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, "authentication is not configured")
	}
	id, err := s.cfg.Identity(ctx)
	if err != nil {
		return Identity{}, connect.NewError(connect.CodeUnauthenticated, "sign in required")
	}
	return id, nil
}

var errNotFound = connect.NewError(connect.CodeNotFound, "chat not found")

func chatID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, errNotFound // a malformed id is as unknown as any other
	}
	return id, nil
}

func internal(err error) error {
	return connect.NewError(connect.CodeInternal, fmt.Errorf("internal error: %w", err).Error())
}

// owned loads the caller's chat, or NotFound.
func (s *Service) owned(ctx context.Context, q *db.Queries, owner uuid.UUID, id string) (db.Thread, error) {
	tid, err := chatID(id)
	if err != nil {
		return db.Thread{}, err
	}
	t, err := q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: pg(tid), OwnerID: pg(owner)})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, internal(err)
	}
	return t, nil
}

func (s *Service) agent(ctx context.Context, name string) (catalog.Entry, error) {
	return s.lookupAgent(ctx, name, nil)
}

func (s *Service) lookupAgent(ctx context.Context, name string, token a2a.TokenSource) (catalog.Entry, error) {
	var agents Agents
	if s.cfg.Agents != nil {
		agents = s.cfg.Agents()
	}
	if agents == nil {
		return catalog.Entry{}, connect.NewError(connect.CodeUnavailable, "agents are not available")
	}
	var e catalog.Entry
	var err error
	if token == nil {
		e, err = agents.Lookup(ctx, name)
	} else {
		e, err = agents.LookupWithCard(ctx, name, token)
	}
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		return e, connect.Errorf(connect.CodeInvalidArgument, "unknown agent %q", name)
	case err != nil:
		return e, connect.NewError(connect.CodeUnavailable, "agents are temporarily unavailable")
	case !e.Ready:
		return e, connect.Errorf(connect.CodeFailedPrecondition, "agent %q is not ready", name)
	}
	return e, nil
}

func agentTarget(e catalog.Entry) *harnessv1.Target {
	return &harnessv1.Target{Target: &harnessv1.Target_Agent{Agent: &harnessv1.AgentTarget{Name: e.Name, Kind: e.Kind}}}
}

// checkTarget validates a requested target. Agent targets are normalised from the catalog (the kind is the catalog's);
// model ids are checked against the allowlist by T17's sender when it exists.
func (s *Service) checkTarget(ctx context.Context, t *harnessv1.Target) (*harnessv1.Target, error) {
	switch v := t.GetTarget().(type) {
	case nil:
		return nil, nil
	case *harnessv1.Target_Agent:
		e, err := s.agent(ctx, v.Agent.GetName())
		if err != nil {
			return nil, err
		}
		return agentTarget(e), nil
	case *harnessv1.Target_Model:
		if strings.TrimSpace(v.Model.GetModelId()) == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "model_id is required")
		}
		if val, ok := s.cfg.Models.(ModelTargetValidator); ok {
			if err := val.ValidateModelTarget(v.Model.GetModelId(), v.Model.GetMcpServerIds()); err != nil {
				return nil, err
			}
		}
		return &harnessv1.Target{Target: &harnessv1.Target_Model{Model: &harnessv1.ModelTarget{
			ModelId: v.Model.GetModelId(), McpServerIds: v.Model.GetMcpServerIds()}}}, nil
	}
	return nil, connect.NewError(connect.CodeInvalidArgument, "unsupported target")
}

// CreateChat creates an empty chat, optionally with its target already chosen.
func (s *Service) CreateChat(ctx context.Context, req *harnessv1.CreateChatRequest) (*harnessv1.CreateChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	target, err := s.checkTarget(ctx, req.GetTarget())
	if err != nil {
		return nil, err
	}
	cols, err := targetColumns(target)
	if err != nil {
		return nil, internal(err)
	}
	t, err := s.q.CreateThread(ctx, db.CreateThreadParams{OwnerID: pg(id.UserID), TargetKind: cols.TargetKind, AgentName: cols.AgentName,
		Target: cols.Target, ModelID: cols.ModelID, McpServerIds: cols.McpServerIds, Title: "", Origin: "CHAT"})
	if err != nil {
		return nil, internal(err)
	}
	return &harnessv1.CreateChatResponse{Chat: protoChat(chatRow{thread: t})}, nil
}

// ListChats returns the caller's started chats, newest first, in date groups of the caller's calendar.
func (s *Service) ListChats(ctx context.Context, req *harnessv1.ListChatsRequest) (*harnessv1.ListChatsResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	loc := time.UTC
	if tz := req.GetTimeZone(); tz != "" {
		if loc, err = time.LoadLocation(tz); err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "unknown time zone %q", tz)
		}
	}
	size := int(req.GetPageSize())
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	p := db.ListOwnedChatsParams{OwnerID: pg(id.UserID), PageSize: int32(size + 1), ModelOnly: req.GetModelChats(), Archive: "ACTIVE"}
	switch req.GetArchiveFilter() {
	case harnessv1.ArchiveFilter_ARCHIVE_FILTER_ARCHIVED:
		p.Archive = "ARCHIVED"
	case harnessv1.ArchiveFilter_ARCHIVE_FILTER_ALL:
		p.Archive = "ALL"
	}
	if name := req.GetAgentName(); name != "" {
		p.AgentName = pgtype.Text{String: name, Valid: true}
	}
	after, err := decodePageToken(req.GetPageToken())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "invalid page token")
	}
	if after != nil {
		p.AfterActivity = pgtype.Timestamptz{Time: after.at, Valid: true}
		p.AfterID = pg(after.id)
	}
	rows, err := s.q.ListOwnedChats(ctx, p)
	if err != nil {
		return nil, internal(err)
	}
	resp := &harnessv1.ListChatsResponse{}
	if len(rows) > size {
		last := rows[size-1]
		resp.NextPageToken = encodePageToken(last.LastActivity.Time, fromPG(last.ID))
		rows = rows[:size]
	}
	now := s.cfg.Now()
	var current *harnessv1.ChatGroupItems
	for _, r := range rows {
		g := chatGroup(now, r.LastActivity.Time, loc)
		if current == nil || current.Group != g {
			current = &harnessv1.ChatGroupItems{Group: g}
			resp.Groups = append(resp.Groups, current)
		}
		current.Chats = append(current.Chats, protoChat(rowOfList(r)))
	}
	return resp, nil
}

type pageToken struct {
	at time.Time
	id uuid.UUID
}

func encodePageToken(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixMicro(), 10) + ":" + id.String()))
}

func decodePageToken(tok string) (*pageToken, error) {
	if tok == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return nil, err
	}
	micro, id, ok := strings.Cut(string(raw), ":")
	if !ok {
		return nil, errors.New("malformed")
	}
	n, err := strconv.ParseInt(micro, 10, 64)
	if err != nil {
		return nil, err
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return nil, err
	}
	return &pageToken{at: time.UnixMicro(n).UTC(), id: u}, nil
}

// GetChat returns the chat, its messages and its stored events from one consistent snapshot, with the cursor to resume streaming from.
func (s *Service) GetChat(ctx context.Context, req *harnessv1.GetChatRequest) (*harnessv1.GetChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	tid, err := chatID(req.GetChatId())
	if err != nil {
		return nil, err
	}
	tx, err := s.cfg.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, internal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	resp, err := ReadOwnedSnapshot(ctx, s.q.WithTx(tx), pg(id.UserID), pg(tid))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, internal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, internal(err)
	}
	if err := s.refreshAttachments(ctx, id.UserID, tid, resp.Messages); err != nil {
		return nil, internal(err)
	}
	return resp, nil
}

// ReadOwnedSnapshot reads the owner-scoped chat projection without contacting
// attachment storage. Supply queries on a repeatable-read transaction.
func ReadOwnedSnapshot(ctx context.Context, q *db.Queries, owner, thread pgtype.UUID) (*harnessv1.GetChatResponse, error) {
	row, err := q.GetOwnedChat(ctx, db.GetOwnedChatParams{ID: thread, OwnerID: owner})
	if err != nil {
		return nil, err
	}
	msgs, err := q.ListThreadMessages(ctx, thread)
	if err != nil {
		return nil, err
	}
	events, err := q.ReplayChatEvents(ctx, db.ReplayChatEventsParams{ThreadID: thread})
	if err != nil {
		return nil, err
	}
	resp := &harnessv1.GetChatResponse{Chat: protoChat(rowOfGet(row))}
	for _, m := range msgs {
		pm, err := protoMessage(m)
		if err != nil {
			return nil, err
		}
		resp.Messages = append(resp.Messages, pm)
	}
	var last int64
	for _, e := range events {
		pe, err := protoEvent(e)
		if err != nil {
			return nil, err
		}
		resp.Events = append(resp.Events, pe)
		last = e.ID
	}
	if last > 0 {
		resp.LastEventId = strconv.FormatInt(last, 10)
	}
	return resp, nil
}

func (s *Service) refreshAttachments(ctx context.Context, owner, thread uuid.UUID, messages []*harnessv1.Message) error {
	if s.cfg.Attachments == nil {
		return nil
	}
	refs := make(map[uuid.UUID][]*harnessv1.Attachment)
	var ids []uuid.UUID
	for _, msg := range messages {
		for _, part := range msg.GetParts() {
			file := part.GetFile()
			if file == nil {
				continue
			}
			id, err := uuid.Parse(file.GetId())
			if err != nil {
				continue
			}
			if len(refs[id]) == 0 {
				ids = append(ids, id)
			}
			refs[id] = append(refs[id], file)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	expired, err := s.cfg.Attachments.Expired(ctx, owner, thread, ids)
	if err != nil {
		return err
	}
	for id, gone := range expired {
		if gone {
			for _, file := range refs[id] {
				file.Expired, file.DownloadUrl = true, ""
			}
		}
	}
	return nil
}

// SendMessage accepts a user turn. The reply is not awaited: it is written to the chat's events as it
// happens, and StreamChat delivers it. A repeated request_id returns the first message without sending again.
func (s *Service) SendMessage(ctx context.Context, req *harnessv1.SendMessageRequest) (*harnessv1.SendMessageResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	thread, err := s.owned(ctx, s.q, id.UserID, req.GetChatId())
	if err != nil {
		return nil, err
	}
	if thread.Archived {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "restore this chat from All chats to continue it")
	}
	text, attIDs, err := textOf(req.GetParts())
	if err != nil {
		return nil, err
	}
	requestID := req.GetRequestId()
	if len(requestID) > maxRequestID {
		return nil, connect.NewError(connect.CodeInvalidArgument, "request_id is too long")
	}
	if requestID != "" {
		if m, err := s.q.GetMessageByRequestID(ctx, db.GetMessageByRequestIDParams{ThreadID: thread.ID, RequestID: pgtype.Text{String: requestID, Valid: true}}); err == nil {
			return s.messageResponse(m)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, internal(err)
		}
	}

	target := threadTarget(thread)
	changed := false
	switch {
	case !thread.TargetLocked:
		if name, rest, ok := parseMention(text); ok {
			e, err := s.agent(ctx, name)
			if err != nil {
				return nil, err
			}
			target, text, changed = agentTarget(e), rest, true
		} else if req.GetTarget() != nil {
			if target, err = s.checkTarget(ctx, req.GetTarget()); err != nil {
				return nil, err
			}
			changed = true
		}
	case req.GetTarget() != nil:
		if target, changed, err = s.relock(ctx, thread, req.GetTarget()); err != nil {
			return nil, err
		}
	}
	if text == "" && len(attIDs) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the message is empty")
	}
	if target == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "choose a model or an agent first")
	}
	if _, model := target.GetTarget().(*harnessv1.Target_Model); model && s.cfg.Models == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "model chats are not available yet: they are served by the generic chat agent")
	}
	if open, err := s.q.HasOpenTask(ctx, thread.ID); err != nil {
		return nil, internal(err)
	} else if open {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "a turn is already running or waiting in this chat")
	}
	token, err := id.Token()
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in required")
	}

	// Resolve attachments for delivery to the agent.
	var files []a2a.FileRef
	var attInfos []db.Attachment
	if len(attIDs) > 0 {
		if targetAgent := target.GetAgent(); targetAgent != nil {
			e, err := s.lookupAgent(ctx, targetAgent.GetName(), func(context.Context) (string, error) { return token, nil })
			if err != nil {
				return nil, err
			}
			if !e.AcceptsFiles() {
				return nil, connect.Errorf(connect.CodeInvalidArgument, "agent %q does not accept file attachments", e.Name)
			}
		}
		if s.cfg.Attachments == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "attachments are unavailable")
		}
		attInfos, files, err = s.cfg.Attachments.Resolve(ctx, id.UserID, fromPG(thread.ID), attIDs)
		if err != nil {
			return nil, err
		}
	}

	msg, created, err := s.store(ctx, thread, target, changed, partsJSON(text, attInfos), requestID)
	if err != nil {
		return nil, err
	}
	if !created {
		return s.messageResponse(msg) // a concurrent twin of this request won
	}
	if blocked, err := s.refuseUnconnected(ctx, id.UserID, thread, target); err != nil {
		return nil, err
	} else if blocked {
		// The message stays (the Connect prompt's Retry resends it); no task was started, so the chat is not busy.
		if err = s.q.LockThreadTarget(ctx, db.LockThreadTargetParams{ID: thread.ID, Title: title(text)}); err != nil {
			return nil, internal(err)
		}
		return s.messageResponse(msg)
	}
	if err = s.dispatch(ctx, id.UserID, thread, target, text, token, files); err != nil {
		_ = s.q.DeleteMessage(context.WithoutCancel(ctx), msg.ID) // nothing was started, so the message must not linger
		return nil, err
	}
	titleText := text
	if titleText == "" && len(attInfos) > 0 {
		titleText = attInfos[0].Name
	}
	if err = s.q.LockThreadTarget(ctx, db.LockThreadTargetParams{ID: thread.ID, Title: title(titleText)}); err != nil {
		return nil, internal(err)
	}
	return s.messageResponse(msg)
}

// relock handles a target on a started chat: agent chats never change, model chats may change model and servers.
func (s *Service) relock(ctx context.Context, thread db.Thread, requested *harnessv1.Target) (*harnessv1.Target, bool, error) {
	current := threadTarget(thread)
	switch cur := current.GetTarget().(type) {
	case *harnessv1.Target_Agent:
		if got := requested.GetAgent(); got == nil || got.GetName() != cur.Agent.GetName() {
			return nil, false, connect.NewError(connect.CodeFailedPrecondition, "the target of a started chat cannot change")
		}
		return current, false, nil
	case *harnessv1.Target_Model:
		if requested.GetModel() == nil {
			return nil, false, connect.NewError(connect.CodeFailedPrecondition, "the target of a started chat cannot change kind")
		}
		next, err := s.checkTarget(ctx, requested)
		return next, err == nil, err
	}
	return nil, false, connect.NewError(connect.CodeFailedPrecondition, "the chat has no target")
}

// store writes the target (when it changed) and the user message in one transaction. created is false when the
// request id was already used, in which case the stored message is returned.
func (s *Service) store(ctx context.Context, thread db.Thread, target *harnessv1.Target, changed bool, parts []byte, requestID string) (db.Message, bool, error) {
	tx, err := s.cfg.Pool.Begin(ctx)
	if err != nil {
		return db.Message{}, false, internal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	if changed {
		cols, err := targetColumns(target)
		if err != nil {
			return db.Message{}, false, internal(err)
		}
		cols.ID, cols.OwnerID = thread.ID, thread.OwnerID
		if _, err = q.SetThreadTarget(ctx, cols); err != nil {
			return db.Message{}, false, internal(err)
		}
	}
	p := db.CreateUserMessageParams{ThreadID: thread.ID, ContentParts: parts}
	if requestID != "" {
		p.RequestID = pgtype.Text{String: requestID, Valid: true}
	}
	msg, err := q.CreateUserMessage(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		existing, gerr := q.GetMessageByRequestID(ctx, db.GetMessageByRequestIDParams{ThreadID: thread.ID, RequestID: p.RequestID})
		if gerr != nil {
			return db.Message{}, false, internal(gerr)
		}
		return existing, false, nil
	}
	if err != nil {
		return db.Message{}, false, internal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return db.Message{}, false, internal(err)
	}
	return msg, true, nil
}

// refuseUnconnected is the pre-flight check: when the target acts through an app the user has not connected (or
// whose credential expired) it records a not_connected chat error instead of sending the turn. A disabled store or a
// failed lookup never blocks.
func (s *Service) refuseUnconnected(ctx context.Context, owner uuid.UUID, thread db.Thread, target *harnessv1.Target) (bool, error) {
	if s.cfg.Connections == nil {
		return false, nil
	}
	checker := s.cfg.Connections()
	if checker == nil {
		return false, nil
	}
	var servers []string
	who := "this chat"
	switch t := target.GetTarget().(type) {
	case *harnessv1.Target_Agent:
		e, err := s.agent(ctx, t.Agent.GetName())
		if err != nil {
			return false, nil // dispatch reports it
		}
		servers, who = e.UserMCPServers, "the "+e.Name+" agent"
	case *harnessv1.Target_Model:
		servers = t.Model.GetMcpServerIds()
	}
	gaps, err := checker.Check(ctx, owner, servers)
	if err != nil {
		checker.Log("chat "+fromPG(thread.ID).String(), err)
		return false, nil
	}
	if len(gaps) == 0 {
		return false, nil
	}
	ev := &harnessv1.ChatEvent{CreatedAt: timestamppb.New(s.cfg.Now()), Event: &harnessv1.ChatEvent_Error{Error: gaps[0].ChatError(who)}}
	if err := a2a.NewStore(s.cfg.Pool, s.q).Commit(ctx, fromPG(thread.ID), nil, "", []*harnessv1.ChatEvent{ev}); err != nil {
		return false, internal(err)
	}
	return true, nil
}

// dispatch hands the turn to the tracker (agents) or the model sender, mapping refusals to API errors.
func (s *Service) dispatch(ctx context.Context, owner uuid.UUID, thread db.Thread, target *harnessv1.Target, text, token string, files []a2a.FileRef) error {
	switch t := target.GetTarget().(type) {
	case *harnessv1.Target_Model:
		err := s.cfg.Models.SendModelTurn(ctx, ModelTurn{Owner: owner, Thread: fromPG(thread.ID), Model: t.Model.GetModelId(),
			MCPServers: t.Model.GetMcpServerIds(), Text: text, Token: token, Files: files})
		var refusal *connect.Error
		if errors.As(err, &refusal) {
			return err
		}
		return sendError(err)
	case *harnessv1.Target_Agent:
		e, err := s.agent(ctx, t.Agent.GetName())
		if err != nil {
			return err
		}
		var runner Runner
		if s.cfg.Runner != nil {
			runner = s.cfg.Runner()
		}
		if runner == nil {
			return connect.NewError(connect.CodeUnavailable, "agents are not available")
		}
		_, err = runner.Send(ctx, a2a.Turn{Owner: owner, Thread: fromPG(thread.ID), Agent: e.Ref, AgentName: e.Name, Text: text, Token: token, Files: files})
		return sendError(err)
	}
	return connect.NewError(connect.CodeFailedPrecondition, "the chat has no target")
}

func sendError(err error) error {
	var status *a2a.StatusError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, a2a.ErrBusy):
		return connect.NewError(connect.CodeFailedPrecondition, "a turn is already running in this chat")
	case errors.As(err, &status) && status.Status == 429:
		if a2a.IsBudgetLimit(status.Header, status.Body) {
			return connect.NewError(connect.CodeResourceExhausted, "budget reached")
		}
		return connect.NewError(connect.CodeUnavailable, "the model is rate limited right now; try again in a moment")
	case errors.Is(err, a2a.ErrNoToken):
		return connect.NewError(connect.CodeUnauthenticated, "sign in required")
	case errors.Is(err, a2a.ErrNotFound), errors.Is(err, a2a.ErrWrongTarget):
		return errNotFound
	}
	if ce := a2a.ChatErrorFromError(err); ce != nil {
		switch {
		case ce.GetMessage() == "You don't have access to this agent":
			return connect.NewError(connect.CodePermissionDenied, ce.GetMessage())
		case ce.GetCode() == harnessv1.ChatErrorCode_CHAT_ERROR_CODE_SESSION_EXPIRED:
			// The gateway rejected the user's token: signing in again fixes it.
			return connect.NewError(connect.CodeUnauthenticated, "sign in required")
		}
	}
	return connect.NewError(connect.CodeUnavailable, "the agent could not take this message")
}

func (s *Service) messageResponse(m db.Message) (*harnessv1.SendMessageResponse, error) {
	pm, err := protoMessage(m)
	if err != nil {
		return nil, internal(err)
	}
	return &harnessv1.SendMessageResponse{Message: pm}, nil
}

// textOf accepts text and attachment parts; it extracts the text and returns attachment IDs.
func textOf(parts []*harnessv1.Part) (string, []uuid.UUID, error) {
	var b strings.Builder
	var attIDs []uuid.UUID
	seen := make(map[uuid.UUID]bool)
	for _, p := range parts {
		switch content := p.GetContent().(type) {
		case *harnessv1.Part_Text:
			b.WriteString(content.Text)
		case *harnessv1.Part_File:
			id, err := uuid.Parse(content.File.GetId())
			if err != nil {
				return "", nil, connect.Errorf(connect.CodeInvalidArgument, "invalid attachment id %q", content.File.GetId())
			}
			if seen[id] {
				return "", nil, connect.NewError(connect.CodeInvalidArgument, "duplicate attachment ID")
			}
			seen[id] = true
			attIDs = append(attIDs, id)
		default:
			return "", nil, connect.NewError(connect.CodeInvalidArgument, "unsupported part type")
		}
	}
	text := strings.TrimSpace(b.String())
	if text == "" && len(attIDs) == 0 {
		return "", nil, connect.NewError(connect.CodeInvalidArgument, "the message is empty")
	}
	if len(text) > maxMessageBytes {
		return "", nil, connect.NewError(connect.CodeInvalidArgument, "the message is too long")
	}
	return text, attIDs, nil
}

// StreamChat replays the chat's events after the cursor, then tails new ones until the client goes away.
// It answers at once with an empty response (so the stream opens even when idle) and then, while idle, sends the
// same keepalive every Heartbeat (20s by default), so proxies do not cut the stream. Delivery is driven by the shared listener plus a read after every wake-up and heartbeat, so
// no event is skipped or repeated.
func (s *Service) StreamChat(ctx context.Context, req *harnessv1.StreamChatRequest, stream harnessv1connect.ChatServiceStreamChatServerStream) error {
	id, err := s.who(ctx)
	if err != nil {
		return err
	}
	thread, err := s.owned(ctx, s.q, id.UserID, req.GetChatId())
	if err != nil {
		return err
	}
	var cursor int64
	if after := req.GetAfterEventId(); after != "" {
		if cursor, err = strconv.ParseInt(after, 10, 64); err != nil || cursor < 0 {
			return connect.NewError(connect.CodeInvalidArgument, "invalid after_event_id")
		}
	}
	// Subscribe before the first read, so an event committed in between wakes the loop instead of being missed.
	wake, cancel := s.hub.subscribe(fromPG(thread.ID))
	defer cancel()
	// An immediate empty response opens the stream for the client and any proxy even when nothing is pending.
	if err = stream.Send(&harnessv1.StreamChatResponse{}); err != nil {
		return err
	}
	beat := time.NewTicker(s.cfg.Heartbeat)
	defer beat.Stop()
	for {
		for {
			rows, err := s.q.ListChatEventsAfter(ctx, db.ListChatEventsAfterParams{ThreadID: thread.ID, ID: cursor, Limit: eventBatch})
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return internal(err)
			}
			for _, r := range rows {
				ev, err := protoEvent(r)
				if err != nil {
					return internal(err)
				}
				if err = stream.Send(&harnessv1.StreamChatResponse{Event: ev}); err != nil {
					return err
				}
				cursor = r.ID
			}
			if len(rows) < eventBatch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-wake:
		case <-beat.C:
			if err = stream.Send(&harnessv1.StreamChatResponse{}); err != nil {
				return err
			}
		}
	}
}

// CancelTurn cancels the chat's running turn. The owner may; so may an administrator, who is the one caller
// allowed to touch a chat that is not theirs (and never to approve in it).
func (s *Service) CancelTurn(ctx context.Context, req *harnessv1.CancelTurnRequest) (*harnessv1.CancelTurnResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	tid, err := chatID(req.GetChatId())
	if err != nil {
		return nil, err
	}
	thread, err := s.q.GetThread(ctx, pg(tid))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, internal(err)
	}
	owner := fromPG(thread.OwnerID)
	if owner != id.UserID && !id.IsAdmin {
		return nil, errNotFound
	}
	token, err := id.Token()
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in required")
	}
	var runner Runner
	if s.cfg.Runner != nil {
		runner = s.cfg.Runner()
	}
	if runner == nil {
		return nil, connect.NewError(connect.CodeUnavailable, "agents are not available")
	}
	switch err = runner.Cancel(ctx, owner, tid, token); {
	case err == nil:
		return &harnessv1.CancelTurnResponse{}, nil
	case errors.Is(err, a2a.ErrNotFound):
		return nil, connect.NewError(connect.CodeFailedPrecondition, "no turn is running in this chat")
	}
	return nil, sendError(err)
}

// maxTitleLength bounds a renamed chat title; the first-message title uses the shorter titleLimit.
const maxTitleLength = 120

// UpdateChat renames and/or archives an owned chat. Unset fields keep their current value.
func (s *Service) UpdateChat(ctx context.Context, req *harnessv1.UpdateChatRequest) (*harnessv1.UpdateChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := chatID(req.GetChatId()); err != nil {
		return nil, err
	}
	p := db.UpdateOwnedChatParams{ChatID: pg(uuid.MustParse(req.GetChatId())), OwnerID: pg(id.UserID)}
	if req.Title != nil {
		trimmed := strings.TrimSpace(req.GetTitle())
		if trimmed == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the title is empty")
		}
		if utf8.RuneCountInString(trimmed) > maxTitleLength {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "the title is longer than %d characters", maxTitleLength)
		}
		p.Title = pgtype.Text{String: trimmed, Valid: true}
	}
	if req.Archived != nil {
		p.Archived = pgtype.Bool{Bool: req.GetArchived(), Valid: true}
	}
	if p.Title == (pgtype.Text{}) && p.Archived == (pgtype.Bool{}) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "nothing to update")
	}
	row, err := s.q.UpdateOwnedChat(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, internal(err)
	}
	return &harnessv1.UpdateChatResponse{Chat: protoChat(rowOfUpdate(row))}, nil
}

// DeleteChat permanently removes an owned chat; messages, events and approvals cascade.
func (s *Service) DeleteChat(ctx context.Context, req *harnessv1.DeleteChatRequest) (*harnessv1.DeleteChatResponse, error) {
	id, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	tid, err := chatID(req.GetChatId())
	if err != nil {
		return nil, err
	}
	n, err := s.q.DeleteOwnedThread(ctx, db.DeleteOwnedThreadParams{ID: pg(tid), OwnerID: pg(id.UserID)})
	if err != nil {
		return nil, internal(err)
	}
	if n == 0 {
		return nil, errNotFound
	}
	return &harnessv1.DeleteChatResponse{}, nil
}
