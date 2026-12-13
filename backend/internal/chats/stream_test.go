package chats

import (
	"context"
	"errors"
	"io"
	"strconv"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
)

type received struct {
	resp *harnessv1.StreamChatResponse
	err  error
}

// open starts a StreamChat and returns a channel of what arrives, closed when the stream ends.
func (e *env) open(ctx context.Context, user uuid.UUID, chat, after string) <-chan received {
	e.t.Helper()
	stream, err := e.client.StreamChat(as(ctx, user, &harnessv1.StreamChatRequest{ChatId: chat, AfterEventId: after}))
	if err != nil {
		e.t.Fatal(err)
	}
	out := make(chan received, 256)
	go func() {
		defer close(out)
		for {
			msg, err := stream.Receive()
			if err != nil {
				if errors.Is(err, io.EOF) {
					break
				}
				out <- received{err: err}
				break
			}
			out <- received{resp: msg}
		}

		_ = stream.Close()
	}()
	return out
}

// take collects n events (ignoring keepalives), failing on timeout or error.
func take(t *testing.T, ch <-chan received, n int) []*harnessv1.ChatEvent {
	t.Helper()
	var events []*harnessv1.ChatEvent
	timeout := time.After(10 * time.Second)
	for len(events) < n {
		select {
		case r, ok := <-ch:
			if !ok {
				t.Fatalf("stream ended after %d of %d events", len(events), n)
			}
			if r.err != nil {
				t.Fatalf("stream error after %d events: %v", len(events), r.err)
			}
			if r.resp.Event != nil {
				events = append(events, r.resp.Event)
			}
		case <-timeout:
			t.Fatalf("timed out with %d of %d events", len(events), n)
		}
	}
	return events
}

func ids(events []*harnessv1.ChatEvent) []int64 {
	out := make([]int64, len(events))
	for i, e := range events {
		out[i] = mustInt(e.Id)
	}
	return out
}

func strictlyIncreasing(t *testing.T, got []int64) {
	t.Helper()
	for i := 1; i < len(got); i++ {
		if got[i-1] >= got[i] {
			t.Fatalf("event ids repeat or go backwards: %v", got)
		}
	}
}

func TestStreamReplaysThenTailsLiveEvents(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "first"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	history := e.get(alice, chat).Events
	if len(history) == 0 {
		t.Fatal("expected a first turn in the log")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := e.open(ctx, alice, chat, "")
	replayed := take(t, ch, len(history))
	if got, want := ids(replayed), ids(history); len(got) != len(want) || got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
		t.Fatalf("replay %v, want %v", got, want)
	}

	// A second turn arrives live through the shared listener, with nothing repeated.
	if _, err := e.send(alice, chat, "second"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	all := e.get(alice, chat).Events
	live := take(t, ch, len(all)-len(history))
	strictlyIncreasing(t, append(ids(replayed), ids(live)...))
	if last := live[len(live)-1]; last.GetTaskStateChange().GetState() != harnessv1.TaskState_TASK_STATE_COMPLETED {
		t.Fatalf("the live tail should end with the turn completing, got %v", last)
	}
	if got, want := ids(live), ids(all[len(history):]); got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
		t.Fatalf("live %v, want %v", got, want)
	}
}

func TestStreamResumesFromACursorWithoutGapsOrRepeats(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	if _, err := e.send(alice, chat, "hello"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	snapshot := e.get(alice, chat)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// From the middle: exactly the rest.
	mid := snapshot.Events[len(snapshot.Events)/2]
	rest := take(t, e.open(ctx, alice, chat, mid.Id), len(snapshot.Events)-len(snapshot.Events)/2-1)
	want := ids(snapshot.Events[len(snapshot.Events)/2+1:])
	if got := ids(rest); len(got) != len(want) || got[0] != want[0] || got[len(got)-1] != want[len(want)-1] {
		t.Fatalf("resumed %v, want %v", got, want)
	}

	// From GetChat's cursor: nothing yet, then only what happens next.
	ch := e.open(ctx, alice, chat, snapshot.LastEventId)
	select {
	case r := <-ch:
		if r.resp != nil && r.resp.Event != nil {
			t.Fatalf("event %v came before anything happened", r.resp.Event)
		}
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := e.send(alice, chat, "more"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	fresh := e.get(alice, chat).Events[len(snapshot.Events):]
	got := take(t, ch, len(fresh))
	strictlyIncreasing(t, ids(got))
	if ids(got)[0] <= mustInt(snapshot.LastEventId) || ids(got)[0] != ids(fresh)[0] {
		t.Fatalf("resumed %v after cursor %s, want %v", ids(got), snapshot.LastEventId, ids(fresh))
	}

	for _, bad := range []string{"abc", "-1"} {
		stream, err := e.client.StreamChat(as(ctx, alice, &harnessv1.StreamChatRequest{ChatId: chat, AfterEventId: bad}))
		if err != nil {
			t.Fatal(err)
		}
		var streamErr error
		for {
			_, err := stream.Receive()
			if err != nil {
				streamErr = err
				break
			}
		}
		if errors.Is(streamErr, io.EOF) {
			streamErr = nil
		}
		if code(streamErr) != connect.CodeInvalidArgument {
			t.Fatalf("cursor %q: %v", bad, streamErr)
		}
	}
}

func TestStreamsShareOneListenerAndCleanUpOnDisconnect(t *testing.T) {
	e := newEnv(t, nil)
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	eventually(t, "listener to connect", func() bool { return e.hub.connects.Load() == 1 })

	var cancels []context.CancelFunc
	var chans []<-chan received
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		chans = append(chans, e.open(ctx, alice, chat, ""))
	}
	eventually(t, "five subscribers", func() bool { return e.hub.subscribers() == 5 })
	if _, err := e.send(alice, chat, "fan out"); err != nil {
		t.Fatal(err)
	}
	e.finished(chat)
	n := len(e.get(alice, chat).Events)
	for i, ch := range chans {
		if got := take(t, ch, n); len(got) != n {
			t.Fatalf("subscriber %d got %d of %d", i, len(got), n)
		}
	}
	if c := e.hub.connects.Load(); c != 1 {
		t.Fatalf("%d listener connections for 5 streams", c)
	}

	for _, cancel := range cancels {
		cancel()
	}
	eventually(t, "all subscriptions to end", func() bool { return e.hub.subscribers() == 0 })
}

func TestStreamKeepsIdleConnectionsAliveAndCatchesMissedNotifications(t *testing.T) {
	e := newEnv(t, nil)
	e.svc.cfg.Heartbeat = 40 * time.Millisecond
	alice := e.db.user(t, "alice")
	chat := e.create(alice, agentOf("cluster-doctor"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := e.open(ctx, alice, chat, "")

	select {
	case r := <-ch:
		if r.err != nil || r.resp.Event != nil {
			t.Fatalf("first message on an idle stream should be a keepalive: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no keepalive")
	}

	// An event written without NOTIFY (a lost wake-up) still arrives at the next heartbeat.
	_, err := e.db.pool.Exec(ctx, `INSERT INTO chat_events (thread_id,payload) VALUES ($1,'{"error":{"code":"CHAT_ERROR_CODE_OTHER","message":"late"}}')`, uuid.MustParse(chat))
	if err != nil {
		t.Fatal(err)
	}
	got := take(t, ch, 1)
	if got[0].GetError().GetMessage() != "late" || got[0].Id == "" {
		t.Fatalf("event = %v", got[0])
	}
	if _, err := strconv.ParseInt(got[0].Id, 10, 64); err != nil {
		t.Fatal(err)
	}
}
