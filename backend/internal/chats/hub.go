package chats

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
)

// hub holds the process's single LISTEN connection and fans notifications out to the streams that wait on a
// chat. A wake-up carries no data: the stream reads its chat's events after its own cursor, so a missed or
// coalesced notification can never lose an event, and a reconnect simply wakes everyone.
type hub struct {
	dsn string
	log *slog.Logger

	connects atomic.Int64 // successful LISTEN connections made, to show streams share one

	mu   sync.Mutex
	subs map[uuid.UUID]map[*subscriber]struct{}
}

type subscriber struct{ wake, title chan struct{} }

func newHub(dsn string, log *slog.Logger) *hub {
	return &hub{dsn: dsn, log: log, subs: map[uuid.UUID]map[*subscriber]struct{}{}}
}

// subscribe separates metadata changes from event bursts so only the former require a thread lookup.
func (h *hub) subscribe(thread uuid.UUID) (*subscriber, func()) {
	s := &subscriber{wake: make(chan struct{}, 1), title: make(chan struct{}, 1)}
	h.mu.Lock()
	if h.subs[thread] == nil {
		h.subs[thread] = map[*subscriber]struct{}{}
	}
	h.subs[thread][s] = struct{}{}
	h.mu.Unlock()
	return s, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[thread], s)
		if len(h.subs[thread]) == 0 {
			delete(h.subs, thread)
		}
	}
}

// subscribers reports how many streams are attached, for tests and diagnostics.
func (h *hub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, set := range h.subs {
		n += len(set)
	}
	return n
}

func (h *hub) notify(thread uuid.UUID, title bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[thread] {
		ch := s.wake
		if title {
			ch = s.title
		}
		select {
		case ch <- struct{}{}:
		default: // a wake-up is already pending
		}
	}
}

func (h *hub) notifyAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, set := range h.subs {
		for s := range set {
			select {
			case s.title <- struct{}{}:
			default:
			}
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
	}
}

// run keeps the listener connected until ctx ends.
func (h *hub) run(ctx context.Context) {
	delay := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		if err := h.listen(ctx); err != nil && ctx.Err() == nil {
			h.log.Warn("chat event listener lost its connection", "error", err)
		}
		if time.Since(started) > 30*time.Second {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 15*time.Second)
	}
}

func (h *hub) listen(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, h.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err = conn.Exec(ctx, "LISTEN "+a2a.ChatEventsChannel); err != nil {
		return err
	}
	h.connects.Add(1)
	h.notifyAll() // anything that happened while disconnected
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		payload, title := strings.CutPrefix(n.Payload, "title:")
		if id, err := uuid.Parse(payload); err == nil {
			h.notify(id, title)
		}
	}
}
