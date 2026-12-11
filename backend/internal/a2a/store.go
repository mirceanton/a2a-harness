package a2a

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"google.golang.org/protobuf/encoding/protojson"
)

// ErrNotFound means a thread, task or context does not exist for this owner. It is deliberately
// the same answer for "missing" and "belongs to someone else".
var ErrNotFound = errors.New("a2a: not found")

// ChatEventsChannel is the Postgres NOTIFY channel that fires (payload: thread id) whenever chat events are
// appended, from any replica. Streaming handlers LISTEN on it instead of polling.
const ChatEventsChannel = "harness_chat_events"

// Store is the Postgres side of the tracker. Every lookup is scoped by owner.
type Store struct {
	pool *pgxpool.Pool
	q    *db.Queries
}

// NewStore wraps the application pool.
func NewStore(pool *pgxpool.Pool, q *db.Queries) *Store { return &Store{pool: pool, q: q} }

func pg(id uuid.UUID) pgtype.UUID { return pgtype.UUID{Bytes: id, Valid: true} }

func fromPG(id pgtype.UUID) uuid.UUID { return uuid.UUID(id.Bytes) }

// Thread returns an agent thread owned by owner.
func (s *Store) Thread(ctx context.Context, owner, thread uuid.UUID) (db.Thread, error) {
	t, err := s.q.GetOwnedThread(ctx, db.GetOwnedThreadParams{ID: pg(thread), OwnerID: pg(owner)})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ContextID returns the A2A context bound to the thread, or "" before the first turn.
func (s *Store) ContextID(ctx context.Context, owner, thread uuid.UUID) (string, error) {
	c, err := s.q.GetOwnedAgentContext(ctx, db.GetOwnedAgentContextParams{OwnerID: pg(owner), ThreadID: pg(thread)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return c.A2aContextID, err
}

// BindContext records the context Kagent assigned to the thread. A different context already bound to
// the thread is an error: a chat never changes context.
func (s *Store) BindContext(ctx context.Context, owner, thread uuid.UUID, agent, contextID string) error {
	c, err := s.q.CreateAgentContextIfAbsent(ctx, db.CreateAgentContextIfAbsentParams{
		OwnerID: pg(owner), ThreadID: pg(thread), AgentName: agent, A2aContextID: contextID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if c.A2aContextID != contextID {
		return fmt.Errorf("a2a: thread is bound to another context")
	}
	return nil
}

// TaskInput describes a task to track.
type TaskInput struct {
	Owner, Thread     uuid.UUID
	Agent             AgentRef
	TaskID, ContextID string
	State             string
	PushToken         string
	Deadline          time.Time
}

// Track inserts or refreshes a task. A task id that already belongs to another owner or thread yields
// ErrNotFound, so ids Kagent never issued to this user are rejected (Kagent itself has no isolation, S1).
func (s *Store) Track(ctx context.Context, in TaskInput) (db.Task, error) {
	p := db.TrackTaskParams{OwnerID: pg(in.Owner), ThreadID: pg(in.Thread), A2aTaskID: in.TaskID, A2aContextID: in.ContextID,
		State: in.State, AgentNamespace: in.Agent.Namespace, AgentName: in.Agent.Name}
	if in.PushToken != "" {
		p.PushTokenHash = hashToken(in.PushToken) // only the hash is stored; the raw token lives in the callback URL
	}
	if !in.Deadline.IsZero() {
		p.Deadline = pgtype.Timestamptz{Time: in.Deadline, Valid: true}
	}
	t, err := s.q.TrackTask(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// OwnedTask looks a task up by its A2A id for this owner and thread.
func (s *Store) OwnedTask(ctx context.Context, owner, thread uuid.UUID, taskID string) (db.Task, error) {
	t, err := s.q.GetOwnedTask(ctx, db.GetOwnedTaskParams{OwnerID: pg(owner), ThreadID: pg(thread), A2aTaskID: taskID})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// TaskByPushToken resolves a push callback to its task.
func (s *Store) TaskByPushToken(ctx context.Context, token string) (db.Task, error) {
	t, err := s.q.GetTaskByPushTokenHash(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ActiveTask returns the owner's most recent task in the thread that has not finished.
func (s *Store) ActiveTask(ctx context.Context, owner, thread uuid.UUID) (db.Task, error) {
	tasks, err := s.q.ListOwnedThreadTasks(ctx, db.ListOwnedThreadTasksParams{OwnerID: pg(owner), ThreadID: pg(thread)})
	if err != nil {
		return db.Task{}, err
	}
	for i := len(tasks) - 1; i >= 0; i-- {
		if !StateFromDB(tasks[i].State).Terminal() {
			return tasks[i], nil
		}
	}
	return db.Task{}, ErrNotFound
}

// Open lists tasks that have not reached a terminal state.
func (s *Store) Open(ctx context.Context) ([]db.Task, error) { return s.q.ListOpenTasks(ctx) }

// Claim takes the lease on a task that nobody touched for staleFor. ok is false when someone else holds it.
func (s *Store) Claim(ctx context.Context, id pgtype.UUID, staleFor time.Duration) (t db.Task, ok bool, err error) {
	t, err = s.q.ClaimStaleTask(ctx, db.ClaimStaleTaskParams{ID: id, StaleSeconds: staleFor.Seconds()})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, nil
	}
	return t, err == nil, err
}

// Heartbeat renews the lease on a task being followed.
func (s *Store) Heartbeat(ctx context.Context, id pgtype.UUID) error {
	return s.q.HeartbeatTask(ctx, id)
}

// SetNeedsUserAction flags (or unflags) a task whose owner must act before it can be followed.
func (s *Store) SetNeedsUserAction(ctx context.Context, id pgtype.UUID, state string, needs bool) (db.Task, error) {
	return s.q.SetTaskTracking(ctx, db.SetTaskTrackingParams{ID: id, State: state, NeedsUserAction: needs})
}

// Events returns the thread's stored events in order, decoded.
func (s *Store) Events(ctx context.Context, thread uuid.UUID) ([]*harnessv1.ChatEvent, error) {
	rows, err := s.q.ReplayChatEvents(ctx, db.ReplayChatEventsParams{ThreadID: pg(thread), ID: 0})
	if err != nil {
		return nil, err
	}
	out := make([]*harnessv1.ChatEvent, 0, len(rows))
	for _, r := range rows {
		ev := &harnessv1.ChatEvent{}
		if err := protojson.Unmarshal(r.Payload, ev); err != nil {
			return nil, fmt.Errorf("decode stored event %d: %w", r.ID, err)
		}
		ev.Id = fmt.Sprint(r.ID)
		out = append(out, ev)
	}
	return out, nil
}

// Commit stores events, agent messages and the task state in one transaction and wakes listeners.
// Event payloads are protojson ChatEvents without ids; the row id is the event id (T11 sets it when serving).
// Completed agent messages are also written to messages with content_parts as a JSON array of protojson Parts.
func (s *Store) Commit(ctx context.Context, thread uuid.UUID, task *db.Task, state string, events []*harnessv1.ChatEvent) error {
	if len(events) == 0 && state == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)
	for _, ev := range events {
		payload, err := protojson.Marshal(ev)
		if err != nil {
			return err
		}
		if _, err = q.AppendChatEvent(ctx, db.AppendChatEventParams{ThreadID: pg(thread), Payload: payload}); err != nil {
			return err
		}
		if done := ev.GetMessageCompleted().GetMessage(); done != nil {
			if err = saveMessage(ctx, q, thread, done); err != nil {
				return err
			}
		}
	}
	if task != nil && state != "" {
		if _, err = q.SetTaskTracking(ctx, db.SetTaskTrackingParams{ID: task.ID, State: state, NeedsUserAction: false}); err != nil {
			return err
		}
	}
	if len(events) > 0 {
		if err = q.TouchThread(ctx, pg(thread)); err != nil {
			return err
		}
		if err = q.NotifyChatEvent(ctx, thread.String()); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func saveMessage(ctx context.Context, q *db.Queries, thread uuid.UUID, m *harnessv1.Message) error {
	parts := []byte("[")
	for i, p := range m.GetParts() {
		b, err := protojson.Marshal(p)
		if err != nil {
			return err
		}
		if i > 0 {
			parts = append(parts, ',')
		}
		parts = append(parts, b...)
	}
	parts = append(parts, ']')
	_, err := q.CreateMessage(ctx, db.CreateMessageParams{ThreadID: pg(thread), Author: "AGENT",
		AgentName: pgtype.Text{String: m.GetAgentName(), Valid: m.GetAgentName() != ""}, ContentParts: parts,
		A2aTaskID: pgtype.Text{String: m.GetTaskId(), Valid: m.GetTaskId() != ""}})
	return err
}
