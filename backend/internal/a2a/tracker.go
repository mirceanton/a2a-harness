package a2a

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
	"github.com/mirceanton/a2a-harness/backend/internal/telemetry/usage"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	// ErrBusy means this replica is already consuming a turn for the thread.
	ErrBusy = errors.New("a2a: a turn is already running in this chat")
	// ErrWrongTarget means the thread is not an agent chat with the requested agent.
	ErrWrongTarget = errors.New("a2a: chat does not target this agent")
	// ErrPushDisabled means no public push callback base URL is configured.
	ErrPushDisabled = errors.New("a2a: push notifications are not configured")
	// ErrForeignTask means Kagent returned a task id that belongs to someone else's chat.
	ErrForeignTask = errors.New("a2a: task is not owned by this chat")
)

// UserTokens yields a user's current access token without a request, for background work (resuming after a
// restart, push reconciliation). T05 provides it from the stored, refreshable session.
// ErrNoToken, or any error, means the user must sign in again.
type UserTokens interface {
	TokenForUser(ctx context.Context, userID uuid.UUID) (string, error)
}

// TaskInfo describes a task update for observers.
type TaskInfo struct {
	Owner, Thread     uuid.UUID
	Agent             AgentRef
	TaskID, ContextID string
	State             a2a.TaskState
	// Pause is set while the task waits for the owner (T18 turns it into an approval; T19 into a run state).
	Pause *Pause
}

// Observer is told about task state changes and pauses after they are stored. Calls are synchronous on the
// consuming goroutine, so implementations should be quick and idempotent.
type Observer interface {
	TaskUpdated(ctx context.Context, info TaskInfo)
}

type FileWriter interface {
	SaveGenerated(ctx context.Context, owner, thread uuid.UUID, name, mediaType string, data []byte) (*harnessv1.Attachment, error)
}

// Options configure a Tracker. Gateway and Store are required.
type Options struct {
	Files       FileWriter
	OnRunFailed func(context.Context, uuid.UUID, uuid.UUID, string, string) error
	// OnChatError sees every chat error event stored for a run, with the run's owner (T25 turns an upstream
	// 401 into an Expired check). It must return quickly; start slow work in a goroutine.
	OnChatError func(ctx context.Context, owner uuid.UUID, e *harnessv1.ChatError)
	Gateway     *Gateway
	Store       *Store
	Tokens      UserTokens
	// PushBaseURL is the public origin the gateway-side Kagent calls back (https), for example https://harness.example.com.
	PushBaseURL string
	// MaxRunDuration bounds one followed turn; past it the task is cancelled with a clear chat error. Model calls
	// carry the user's access token for the whole turn, so the cap must stay below the minimum validity the token
	// is handed out with (auth.DefaultMinTokenRemaining, 10m). Default 8m.
	MaxRunDuration time.Duration
	// Lease is how long a followed task may go without a heartbeat before another replica or a restart takes it over. Default 30s.
	Lease time.Duration
	// ReconcileInterval is how often push-tracked and paused tasks are re-read as a safety net. Default 5m.
	ReconcileInterval time.Duration
	// Backoff returns the wait before retry n (0-based). Default 1s doubling to 30s.
	Backoff func(n int) time.Duration
	Logger  *slog.Logger
	Now     func() time.Time
}

// Tracker sends messages to agents, consumes the resulting tasks to the end in the server's own
// context (so a closed browser never loses a run), stores normalised events, and re-attaches to unfinished
// tasks after a restart.
type Tracker struct {
	o    Options
	base context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu        sync.Mutex
	active    map[uuid.UUID]*Run
	busy      map[pgtype.UUID]bool
	observers []Observer
}

// NewTracker builds a tracker whose background work lives until Close or ctx is cancelled.
func NewTracker(ctx context.Context, o Options) *Tracker {
	if o.MaxRunDuration <= 0 {
		o.MaxRunDuration = 8 * time.Minute
	}
	if o.Lease <= 0 {
		o.Lease = 30 * time.Second
	}
	if o.ReconcileInterval <= 0 {
		o.ReconcileInterval = 5 * time.Minute
	}
	if o.Backoff == nil {
		o.Backoff = func(n int) time.Duration { return min(time.Second<<min(n, 5), 30*time.Second) }
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	base, stop := context.WithCancel(ctx)
	return &Tracker{o: o, base: base, stop: stop, active: map[uuid.UUID]*Run{}, busy: map[pgtype.UUID]bool{}}
}

// AddObserver registers an observer; call before sending.
func (t *Tracker) AddObserver(o Observer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.observers = append(t.observers, o)
}

// Close stops background work and waits for it. Unfinished tasks stay open in the database and are
// picked up again by the next tracker's Resume.
func (t *Tracker) Close() {
	t.stop()
	t.wg.Wait()
}

// Run is one consumed turn.
type Run struct {
	done chan struct{}
	err  error
}

// Done is closed when the run has finished consuming (task finished, paused, failed or stopped).
func (r *Run) Done() <-chan struct{} { return r.done }

// Wait blocks until the run ends and returns its error.
func (r *Run) Wait(ctx context.Context) error {
	select {
	case <-r.done:
		return r.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Turn is one user message to an agent chat.
type Turn struct {
	Owner, Thread uuid.UUID
	// Agent is the Kagent Agent to call (from the catalog); AgentName is its catalog name stored on the thread.
	Agent     AgentRef
	AgentName string
	Text      string
	// Token is the user's access token for this turn, captured from the request (auth.AccessToken(ctx)).
	// Later calls prefer UserTokens and fall back to it.
	Token string
	// MessageID makes a retried first send idempotent; generated when empty.
	MessageID string
	// Files carries optional attachment file parts.
	Files []FileRef
	// Model marks a model chat served by a generic agent (T17): the thread targets a model, not Agent, so the
	// thread check expects a MODEL target and AgentName stays empty (messages carry no agent attribution).
	Model bool
	// ModelID is the model selected for this turn of a generic chat.
	ModelID string
	// Metadata is attached to the user message (the generic agent reads its per-turn config there).
	Metadata map[string]any
}

type runState struct {
	owner, thread uuid.UUID
	agentName     string
	ref           AgentRef
	agent         *AgentClient
	norm          *Normalizer
	task          *db.Task
	state         a2a.TaskState
	contextBound  bool
	pushToken     string
	deadline      time.Time
	pushOnly      bool
	cancelBeat    context.CancelFunc
}

func (rs *runState) finished() bool { return rs.state.Terminal() || Paused(rs.state) }

func (t *Tracker) tokens(owner uuid.UUID, initial string) TokenSource {
	return func(ctx context.Context) (string, error) {
		if t.o.Tokens != nil {
			if tok, err := t.o.Tokens.TokenForUser(ctx, owner); err == nil && tok != "" {
				return tok, nil
			}
		}
		if initial != "" {
			return initial, nil
		}
		return "", ErrNoToken
	}
}

func (t *Tracker) newState(owner, thread uuid.UUID, agentName, model string, ref AgentRef, token, source string) *runState {
	n := NewNormalizer(agentName, "")
	n.Now = t.o.Now
	return &runState{owner: owner, thread: thread, agentName: agentName, ref: ref, norm: n,
		agent: t.o.Gateway.agent(ref, t.tokens(owner, token), usage.Attribution{
			Owner: owner.String(), Chat: thread.String(), Agent: ref.Name, Model: model, Source: source,
		})}
}

// usageSource maps the thread origin to the usage breakdown marker.
func usageSource(origin string) string {
	if origin == "AUTOMATION_RUN" {
		return "automation"
	}
	return "chat"
}

func (t *Tracker) agentThread(ctx context.Context, owner, thread uuid.UUID, turn Turn) (db.Thread, error) {
	th, err := t.o.Store.Thread(ctx, owner, thread)
	if err != nil {
		return th, err
	}
	if turn.Model {
		if th.TargetKind != "MODEL" {
			return th, ErrWrongTarget
		}
		return th, nil
	}
	if th.TargetKind != "AGENT" || th.AgentName.String != turn.AgentName {
		return th, ErrWrongTarget
	}
	return th, nil
}

func (t *Tracker) begin(thread uuid.UUID) (*Run, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.active[thread]; ok {
		return nil, ErrBusy
	}
	r := &Run{done: make(chan struct{})}
	t.active[thread] = r
	return r, nil
}

func (t *Tracker) end(thread uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.active, thread)
}

func (t *Tracker) running(thread uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, ok := t.active[thread]
	return ok
}

// Send starts a turn: it sends the message (a new context on the chat's first turn, the stored one after),
// streams the task, and keeps consuming in a detached goroutine. It returns after the first event arrived
// or the send was refused; refusals (budget, sign-in, access) are also stored as chat error events and
// returned. The returned Run ends when the task finishes or pauses.
func (t *Tracker) Send(ctx context.Context, turn Turn) (*Run, error) {
	th, err := t.agentThread(ctx, turn.Owner, turn.Thread, turn)
	if err != nil {
		return nil, err
	}
	contextID, err := t.o.Store.ContextID(ctx, turn.Owner, turn.Thread)
	if err != nil {
		return nil, err
	}
	rs := t.newState(turn.Owner, turn.Thread, turn.AgentName, turn.ModelID, turn.Agent, turn.Token, usageSource(th.Origin))
	return t.start(ctx, rs, func(ctx context.Context) iter.Seq2[a2a.Event, error] {
		return rs.agent.Stream(ctx, SendParams{ContextID: contextID, Text: turn.Text, MessageID: turn.MessageID, Files: turn.Files, Metadata: turn.Metadata})
	})
}

// start runs open() in a detached context bounded by MaxRunDuration and consumes it to the end.
func (t *Tracker) start(ctx context.Context, rs *runState, open func(context.Context) iter.Seq2[a2a.Event, error]) (*Run, error) {
	run, err := t.begin(rs.thread)
	if err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithTimeout(t.base, t.o.MaxRunDuration)
	rs.deadline = t.o.Now().Add(t.o.MaxRunDuration)
	next, stopPull := iter.Pull2(open(runCtx))
	abort := func(err error) (*Run, error) {
		stopPull()
		cancel()
		t.stopBeat(rs)
		t.end(rs.thread)
		return nil, err
	}
	ev, err, ok := next()
	if !ok || err != nil {
		if err == nil {
			err = errors.New("a2a: agent returned no events")
		}
		if !IsAlreadyDecided(err) { // a decision that came too late is reported to the decider, not to the chat
			t.recordFailure(ctx, rs, err)
		}
		return abort(err)
	}
	// The first event registers the task before Send returns, so the caller can already decide on or cancel it.
	if err := t.process(runCtx, rs, ev); err != nil {
		return abort(err)
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer close(run.done)
		defer t.end(rs.thread)
		defer cancel()
		defer stopPull()
		defer t.stopBeat(rs)
		run.err = t.consume(runCtx, rs, next)
	}()
	return run, nil
}

func (t *Tracker) consume(ctx context.Context, rs *runState, next func() (a2a.Event, error, bool)) error {
	for !rs.finished() {
		ev, err, ok := next()
		if !ok {
			break
		}
		if err != nil {
			t.o.Logger.Warn("agent stream broke; following the task instead", "thread", rs.thread, "error", err)
			break
		}
		if err := t.process(ctx, rs, ev); err != nil {
			return err
		}
	}
	if rs.finished() || rs.task == nil {
		return nil
	}
	return t.follow(ctx, rs)
}

// recordFailure stores a refused turn as a chat error event so replays show it.
func (t *Tracker) recordFailure(ctx context.Context, rs *runState, err error) {
	ce := ChatErrorFromError(err)
	ev := &harnessv1.ChatEvent{CreatedAt: timestamppb.New(t.o.Now()), Event: &harnessv1.ChatEvent_Error{Error: ce}}
	if cerr := t.o.Store.Commit(ctx, rs.thread, nil, "", []*harnessv1.ChatEvent{ev}); cerr != nil {
		t.o.Logger.Error("store chat error", "thread", rs.thread, "error", cerr)
	}
}

// process normalises one event and stores its effects.
func (t *Tracker) process(ctx context.Context, rs *runState, ev a2a.Event) error {
	u := rs.norm.Normalize(ev)
	return t.apply(ctx, rs, u)
}

func (t *Tracker) apply(ctx context.Context, rs *runState, u Update) error {
	// Storing must survive the run's own cancellation (deadline, shutdown) long enough to record the outcome.
	sctx := context.WithoutCancel(ctx)
	if u.TaskID != "" && rs.task == nil {
		if err := t.register(sctx, rs, u); err != nil {
			return err
		}
	}
	var state string
	changed := u.State != "" && u.State != rs.state
	if changed {
		state = DBState(u.State)
		rs.state = u.State
	}
	if len(u.files) > 0 {
		writeCtx, cancel := context.WithTimeout(sctx, 30*time.Second)
		defer cancel()
		t.saveFiles(writeCtx, rs, u.files)
	}
	if err := t.o.Store.Commit(sctx, rs.thread, rs.task, state, u.Events); err != nil {
		return fmt.Errorf("store events: %w", err)
	}
	if t.o.OnChatError != nil {
		for _, e := range u.Events {
			if ce := e.GetError(); ce != nil {
				t.o.OnChatError(sctx, rs.owner, ce)
			}
		}
	}
	if changed && u.State == a2a.TaskStateFailed && t.o.OnRunFailed != nil {
		if err := t.o.OnRunFailed(sctx, rs.owner, rs.thread, "Run failed", "The agent run failed."); err != nil {
			t.o.Logger.Error("enqueue run failure notification", "error", err)
		}
	}
	if rs.task != nil && (changed || len(u.Events) > 0) {
		t.notify(sctx, rs, u)
	}
	return nil
}

func (t *Tracker) saveFiles(ctx context.Context, rs *runState, files []generatedFile) {
	for _, file := range files {
		part := &harnessv1.Part{Content: &harnessv1.Part_Text{Text: "\nAn agent file could not be saved."}}
		if t.o.Files != nil {
			att, err := t.o.Files.SaveGenerated(ctx, rs.owner, rs.thread, file.name, file.mediaType, file.data)
			if err == nil {
				part.Content = &harnessv1.Part_File{File: att}
			} else {
				t.o.Logger.Warn("could not save generated attachment", "thread", rs.thread, "error", err)
			}
		}
		file.message.Parts = append(file.message.Parts, part)
	}
}

func (t *Tracker) register(ctx context.Context, rs *runState, u Update) error {
	if u.ContextID != "" && !rs.contextBound {
		if err := t.o.Store.BindContext(ctx, rs.owner, rs.thread, rs.agentName, u.ContextID); err != nil {
			return err
		}
		rs.contextBound = true
	}
	state := DBState(u.State)
	if u.State == "" {
		state = DBState(a2a.TaskStateSubmitted)
	}
	in := TaskInput{Owner: rs.owner, Thread: rs.thread, Agent: rs.ref, TaskID: u.TaskID, ContextID: u.ContextID, State: state, PushToken: rs.pushToken}
	if !rs.pushOnly {
		in.Deadline = rs.deadline
	}
	row, err := t.o.Store.Track(ctx, in)
	if errors.Is(err, ErrNotFound) {
		return ErrForeignTask
	}
	if err != nil {
		return err
	}
	rs.task = &row
	if u.State == "" {
		rs.state = a2a.TaskStateSubmitted
	}
	if !rs.pushOnly {
		t.startBeat(rs)
	}
	return nil
}

func (t *Tracker) notify(ctx context.Context, rs *runState, u Update) {
	info := TaskInfo{Owner: rs.owner, Thread: rs.thread, Agent: rs.ref, TaskID: rs.task.A2aTaskID, ContextID: rs.task.A2aContextID, State: rs.state, Pause: u.Pause}
	t.mu.Lock()
	obs := append([]Observer(nil), t.observers...)
	t.mu.Unlock()
	for _, o := range obs {
		o.TaskUpdated(ctx, info)
	}
}

func (t *Tracker) startBeat(rs *runState) {
	ctx, cancel := context.WithCancel(t.base)
	rs.cancelBeat = cancel
	id := rs.task.ID
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		tick := time.NewTicker(max(t.o.Lease/3, time.Millisecond))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := t.o.Store.Heartbeat(ctx, id); err != nil && ctx.Err() == nil {
					t.o.Logger.Warn("task heartbeat failed", "error", err)
				}
			}
		}
	}()
}

func (t *Tracker) stopBeat(rs *runState) {
	if rs.cancelBeat != nil {
		rs.cancelBeat()
	}
}

func (t *Tracker) sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// follow re-reads the task and subscribes to it until it finishes or pauses, riding out dropped streams
// and gateway or agent restarts. Subscribe delivers a snapshot first and never replays, so each snapshot
// is reconciled by the normalizer against what was already stored.
func (t *Tracker) follow(ctx context.Context, rs *runState) error {
	attempt := 0
	for {
		if ctx.Err() != nil {
			return t.stopped(ctx, rs)
		}
		task, err := rs.agent.GetTask(ctx, rs.task.A2aTaskID)
		if err != nil {
			if t.unrecoverable(ctx, rs, err) {
				return err
			}
			if !t.sleep(ctx, t.o.Backoff(attempt)) {
				return t.stopped(ctx, rs)
			}
			attempt++
			continue
		}
		attempt = 0
		if err := t.process(ctx, rs, task); err != nil {
			return err
		}
		if rs.finished() || rs.pushOnly {
			return nil
		}
		for ev, err := range rs.agent.Subscribe(ctx, rs.task.A2aTaskID) {
			if err != nil {
				break
			}
			if perr := t.process(ctx, rs, ev); perr != nil {
				return perr
			}
		}
		if rs.finished() {
			return nil
		}
		if !t.sleep(ctx, t.o.Backoff(0)) {
			return t.stopped(ctx, rs)
		}
	}
}

// unrecoverable handles errors that retrying cannot fix. A missing or rejected token flags the task for the
// user instead of failing it; the next sweep after they sign in picks it up.
func (t *Tracker) unrecoverable(ctx context.Context, rs *runState, err error) bool {
	switch {
	case errors.Is(err, ErrNoToken), errors.Is(err, a2a.ErrUnauthenticated):
		t.needsUserAction(ctx, rs)
		return true
	case errors.Is(err, a2a.ErrTaskNotFound), errors.Is(err, a2a.ErrUnauthorized):
		sctx := context.WithoutCancel(ctx)
		t.recordFailure(sctx, rs, fmt.Errorf("the agent no longer knows this task: %w", err))
		// Close the row as well: an open task with nobody following it locks the
		// chat for sending and deleting, and the sweeper would retry forever.
		_ = t.apply(sctx, rs, Update{State: a2a.TaskStateFailed})
		return true
	}
	return false
}

func (t *Tracker) needsUserAction(ctx context.Context, rs *runState) {
	sctx := context.WithoutCancel(ctx)
	if rs.task == nil {
		return
	}
	if !rs.task.NeedsUserAction {
		ev := &harnessv1.ChatEvent{CreatedAt: timestamppb.New(t.o.Now()), Event: &harnessv1.ChatEvent_Error{Error: &harnessv1.ChatError{
			Code: harnessv1.ChatErrorCode_CHAT_ERROR_CODE_OTHER, Message: "Sign in again to keep following this run"}}}
		if err := t.o.Store.Commit(sctx, rs.thread, nil, "", []*harnessv1.ChatEvent{ev}); err != nil {
			t.o.Logger.Error("store sign-in notice", "error", err)
		}
	}
	row, err := t.o.Store.SetNeedsUserAction(sctx, rs.task.ID, DBState(rs.state), true)
	if err != nil {
		t.o.Logger.Error("flag task for user action", "error", err)
		return
	}
	rs.task = &row
}

// stopped runs when the run's context ended: shutdown leaves the task open for the next start; hitting the
// maximum duration cancels the task so nothing runs unobserved.
func (t *Tracker) stopped(ctx context.Context, rs *runState) error {
	if t.base.Err() != nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ctx.Err()
	}
	return t.expire(ctx, rs)
}

// expire cancels a task that outlived MaxRunDuration and records why.
func (t *Tracker) expire(ctx context.Context, rs *runState) error {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	task, err := rs.agent.Cancel(cctx, rs.task.A2aTaskID)
	if err != nil {
		// The cancel can time out while the agent is still winding down (it may
		// complete the cancellation seconds later), or the task may already be
		// terminal. Reconcile with the agent's actual state: an open row with
		// nobody following it locks the chat for sending and deleting.
		task, err = rs.agent.GetTask(cctx, rs.task.A2aTaskID)
	}
	if err == nil {
		_ = t.apply(cctx, rs, rs.norm.Normalize(task))
	} else if errors.Is(err, a2a.ErrTaskNotFound) {
		// The agent no longer knows the task, so nothing is running: close the row.
		_ = t.apply(cctx, rs, Update{State: a2a.TaskStateCanceled})
	}
	t.recordFailure(cctx, rs, fmt.Errorf("this turn ran longer than %s and was cancelled; ask for a smaller step or send it again", t.o.MaxRunDuration.Round(time.Second)))
	return context.DeadlineExceeded
}

// StartLong sends a message without streaming and registers a push-notification callback, for tasks too long to
// keep a connection open (automations). It returns once the agent accepted the task; Kagent then calls
// POST {PushBaseURL}/api/a2a/push/{token} on completion or when input is needed, and HandlePush reconciles.
func (t *Tracker) StartLong(ctx context.Context, turn Turn) (TaskRef, error) {
	if t.o.PushBaseURL == "" {
		return TaskRef{}, ErrPushDisabled
	}
	th, err := t.agentThread(ctx, turn.Owner, turn.Thread, turn)
	if err != nil {
		return TaskRef{}, err
	}
	contextID, err := t.o.Store.ContextID(ctx, turn.Owner, turn.Thread)
	if err != nil {
		return TaskRef{}, err
	}
	token, err := randomToken()
	if err != nil {
		return TaskRef{}, err
	}
	rs := t.newState(turn.Owner, turn.Thread, turn.AgentName, turn.ModelID, turn.Agent, turn.Token, usageSource(th.Origin))
	rs.pushOnly, rs.pushToken = true, token
	res, err := rs.agent.Send(ctx, SendParams{ContextID: contextID, Text: turn.Text, MessageID: turn.MessageID, Files: turn.Files, Metadata: turn.Metadata, ReturnImmediately: true,
		PushURL: strings.TrimRight(t.o.PushBaseURL, "/") + "/api/a2a/push/" + token})
	if err != nil {
		t.recordFailure(ctx, rs, err)
		return TaskRef{}, err
	}
	if err = t.process(ctx, rs, res); err != nil {
		return TaskRef{}, err
	}
	if rs.task == nil {
		return TaskRef{}, nil // the agent answered with a plain message; nothing to follow
	}
	return TaskRef{TaskID: rs.task.A2aTaskID, ContextID: rs.task.A2aContextID}, nil
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RespondToolApproval resumes a task paused on a tool_approval_request with the owner's decisions (T18).
// It returns ErrAlreadyDecided when the task already finished (for example the expiry job won the race).
func (t *Tracker) RespondToolApproval(ctx context.Context, owner, thread uuid.UUID, taskID, token string, decisions []ToolDecision) (*Run, error) {
	return t.respond(ctx, owner, thread, taskID, token, func(ref TaskRef) (SendParams, error) {
		return ToolApprovalResponse(ref, decisions)
	})
}

// RespondAskUser resumes a task paused on an ask_user_request with the owner's answers (T18).
func (t *Tracker) RespondAskUser(ctx context.Context, owner, thread uuid.UUID, taskID, token, requestID string, answers [][]string) (*Run, error) {
	return t.respond(ctx, owner, thread, taskID, token, func(ref TaskRef) (SendParams, error) {
		return AskUserResponse(ref, requestID, answers)
	})
}

func (t *Tracker) respond(ctx context.Context, owner, thread uuid.UUID, taskID, token string, build func(TaskRef) (SendParams, error)) (*Run, error) {
	row, err := t.o.Store.OwnedTask(ctx, owner, thread, taskID)
	if err != nil {
		return nil, err
	}
	if StateFromDB(row.State).Terminal() {
		return nil, ErrAlreadyDecided
	}
	params, err := build(TaskRef{TaskID: row.A2aTaskID, ContextID: row.A2aContextID})
	if err != nil {
		return nil, err
	}
	th, err := t.o.Store.Thread(ctx, owner, thread)
	if err != nil {
		return nil, err
	}
	ref := AgentRef{Namespace: row.AgentNamespace, Name: row.AgentName}
	rs := t.newState(owner, thread, th.AgentName.String, th.ModelID.String, ref, token, usageSource(th.Origin))
	rs.task, rs.state, rs.contextBound = &row, StateFromDB(row.State), true
	rs.norm.taskID = row.A2aTaskID
	if err := t.seed(ctx, rs); err != nil {
		return nil, err
	}
	run, err := t.start(ctx, rs, func(ctx context.Context) iter.Seq2[a2a.Event, error] { return rs.agent.Stream(ctx, params) })
	if err != nil && IsAlreadyDecided(err) {
		return nil, ErrAlreadyDecided
	}
	return run, err
}

// seed loads the thread's stored events into the run's normalizer.
func (t *Tracker) seed(ctx context.Context, rs *runState) error {
	events, err := t.o.Store.Events(ctx, rs.thread)
	if err != nil {
		return err
	}
	for _, ev := range events {
		rs.norm.Seed(ev)
	}
	return nil
}

// Cancel cancels the chat's unfinished task at the agent (owner or administrator, checked by the caller).
func (t *Tracker) Cancel(ctx context.Context, owner, thread uuid.UUID, token string) error {
	row, err := t.o.Store.ActiveTask(ctx, owner, thread)
	if err != nil {
		return err
	}
	th, err := t.o.Store.Thread(ctx, owner, thread)
	if err != nil {
		return err
	}
	rs := t.newState(owner, thread, th.AgentName.String, th.ModelID.String, AgentRef{Namespace: row.AgentNamespace, Name: row.AgentName}, token, usageSource(th.Origin))
	rs.task, rs.state, rs.contextBound = &row, StateFromDB(row.State), true
	rs.norm.taskID = row.A2aTaskID
	task, err := rs.agent.Cancel(ctx, row.A2aTaskID)
	if err != nil {
		// The task may already be terminal at the agent (a previous cancel landed
		// late, or the run finished on its own). Reconcile with the actual state so
		// Stop unblocks the chat instead of erroring forever.
		fetched, ferr := rs.agent.GetTask(ctx, row.A2aTaskID)
		switch {
		case ferr == nil && (fetched.Status.State.Terminal() || Paused(fetched.Status.State)):
			task = fetched
		case errors.Is(ferr, a2a.ErrTaskNotFound):
			task = &a2a.Task{ID: a2a.TaskID(row.A2aTaskID), ContextID: row.A2aContextID, Status: a2a.TaskStatus{State: a2a.TaskStateCanceled}}
		default:
			return err
		}
	}
	if t.running(thread) {
		return nil // the live consumer sees the CANCELED update itself
	}
	if err := t.seed(ctx, rs); err != nil {
		return err
	}
	return t.process(ctx, rs, task)
}

// Resume re-attaches to unfinished tasks: those nobody has touched for a lease. Call it at start and
// periodically (the module does). Streaming tasks are followed with GetTask + SubscribeToTask; push-tracked
// and paused tasks are re-read once, since a callback or the owner moves them on.
func (t *Tracker) Resume(ctx context.Context) error {
	rows, err := t.o.Store.Open(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		stale := t.o.Lease
		if row.PushTokenHash != nil || row.NeedsUserAction || Paused(StateFromDB(row.State)) {
			stale = t.o.ReconcileInterval
		}
		claimed, ok, err := t.o.Store.Claim(ctx, row.ID, stale)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		t.wg.Add(1)
		go func() {
			defer t.wg.Done()
			if err := t.resumeTask(claimed); err != nil && !errors.Is(err, context.Canceled) {
				t.o.Logger.Warn("resume task", "task", claimed.A2aTaskID, "error", err)
			}
		}()
	}
	return nil
}

func (t *Tracker) resumeTask(row db.Task) error {
	ctx, cancel := context.WithTimeout(t.base, t.o.MaxRunDuration)
	defer cancel()
	owner, thread := fromPG(row.OwnerID), fromPG(row.ThreadID)
	if t.running(thread) {
		return nil
	}
	th, err := t.o.Store.Thread(ctx, owner, thread)
	if err != nil {
		return err
	}
	rs := t.newState(owner, thread, th.AgentName.String, th.ModelID.String, AgentRef{Namespace: row.AgentNamespace, Name: row.AgentName}, "", usageSource(th.Origin))
	rs.task, rs.state, rs.contextBound = &row, StateFromDB(row.State), true
	rs.norm.taskID = row.A2aTaskID
	rs.pushOnly = row.PushTokenHash != nil || Paused(rs.state)
	if err := t.seed(ctx, rs); err != nil {
		return err
	}
	if row.Deadline.Valid && !rs.pushOnly && row.Deadline.Time.Before(t.o.Now()) {
		return t.expire(ctx, rs)
	}
	defer t.stopBeat(rs)
	if !rs.pushOnly {
		t.startBeat(rs)
	}
	err = t.follow(ctx, rs)
	if err == nil && row.NeedsUserAction {
		_, _ = t.o.Store.SetNeedsUserAction(context.WithoutCancel(ctx), rs.task.ID, DBState(rs.state), false)
	}
	return err
}

// HandlePush reconciles the task behind a push callback token: it re-reads the task and stores whatever is new.
// Callbacks can repeat or arrive out of order, so the task read, not the callback body, is the truth.
func (t *Tracker) HandlePush(token string) error {
	row, err := t.o.Store.TaskByPushToken(t.base, token)
	if err != nil {
		return err
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		if err := t.reconcile(row); err != nil && !errors.Is(err, context.Canceled) {
			t.o.Logger.Warn("push reconcile", "task", row.A2aTaskID, "error", err)
		}
	}()
	return nil
}

func (t *Tracker) reconcile(row db.Task) error {
	ctx, cancel := context.WithTimeout(t.base, time.Minute)
	defer cancel()
	t.mu.Lock()
	if t.busy[row.ID] {
		t.mu.Unlock()
		return nil
	}
	t.busy[row.ID] = true
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.busy, row.ID)
		t.mu.Unlock()
	}()
	if t.running(fromPG(row.ThreadID)) {
		return nil
	}
	owner, thread := fromPG(row.OwnerID), fromPG(row.ThreadID)
	th, err := t.o.Store.Thread(ctx, owner, thread)
	if err != nil {
		return err
	}
	rs := t.newState(owner, thread, th.AgentName.String, th.ModelID.String, AgentRef{Namespace: row.AgentNamespace, Name: row.AgentName}, "", usageSource(th.Origin))
	rs.task, rs.state, rs.contextBound, rs.pushOnly = &row, StateFromDB(row.State), true, true
	rs.norm.taskID = row.A2aTaskID
	if err := t.seed(ctx, rs); err != nil {
		return err
	}
	return t.follow(ctx, rs)
}

// RunSweeper calls Resume every Lease until ctx ends (worker for the periodic safety net).
func (t *Tracker) RunSweeper(ctx context.Context) error {
	tick := time.NewTicker(t.o.Lease)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if err := t.Resume(ctx); err != nil && ctx.Err() == nil {
				t.o.Logger.Warn("sweep unfinished tasks", "error", err)
			}
		}
	}
}
