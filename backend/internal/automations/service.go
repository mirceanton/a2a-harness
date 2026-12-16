// Package automations runs agents on a schedule or from a webhook (T22).
//
// A trigger (a cron fire time, a webhook delivery or a test call) inserts a run row keyed by the trigger and, in the
// same transaction, a River job that executes it. The run row's UNIQUE(automation_id, trigger_key) is the single
// guard against double runs: schedulers on every replica may compute the same fire time and a webhook sender may
// retry, and only the first insert starts a run. The job creates the run's chat as the automation's owner, sends the
// rendered prompt to the target agent through the tracker, and the tracker observer follows the task to the run's
// final state.
package automations

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/a2a"
	"github.com/mirceanton/a2a-harness/backend/internal/agents/catalog"
	"github.com/mirceanton/a2a-harness/backend/internal/approvals"
	"github.com/mirceanton/a2a-harness/backend/internal/credentials/preflight"
	"github.com/mirceanton/a2a-harness/backend/internal/db"
)

// Identity is the authenticated caller.
type Identity struct {
	UserID  uuid.UUID
	IsAdmin bool
	// Token returns the caller's access token for calls to the gateway.
	Token func() (string, error)
}

// IdentityFunc resolves the caller from the request context; an error means unauthenticated.
type IdentityFunc func(ctx context.Context) (Identity, error)

// Agents resolves catalog names (catalog.Catalog implements it).
type Agents interface {
	Lookup(ctx context.Context, name string) (catalog.Entry, error)
}

// Runner starts and cancels agent turns (a2a.Tracker implements it).
type Runner interface {
	Send(ctx context.Context, turn a2a.Turn) (*a2a.Run, error)
	Cancel(ctx context.Context, owner, thread uuid.UUID, token string) error
}

// Approvals is the part of the approval service the read-only and auto-approve policies use.
type Approvals interface {
	List(ctx context.Context, who approvals.Identity, o approvals.ListOptions) ([]*harnessv1.Approval, int64, error)
	ApproveWithReason(ctx context.Context, who approvals.Identity, id uuid.UUID, reason string) (*harnessv1.Approval, error)
	Reject(ctx context.Context, who approvals.Identity, id uuid.UUID, reason string) (*harnessv1.Approval, error)
	Cancel(ctx context.Context, who approvals.Identity, id uuid.UUID) (*harnessv1.Approval, error)
}

// Tokens yields an owner's access token for a run that has no request (auth.UserTokenProvider).
type Tokens interface {
	TokenForUser(ctx context.Context, userID uuid.UUID) (string, error)
}

// Notifier tells owners how their runs went (notify.Service).
type Notifier interface {
	RunFailed(ctx context.Context, ownerID, threadID uuid.UUID, title, reason string) error
	RunFinished(ctx context.Context, ownerID, threadID uuid.UUID, title, body string) error
}

// Connections is the connected-apps pre-flight check (preflight.Checker): a run whose agent acts through an app
// its owner has not connected fails with a clear reason instead of starting an agent that is refused at the gateway.
type Connections interface {
	Check(ctx context.Context, user uuid.UUID, servers []string) ([]preflight.Gap, error)
	Log(what string, err error)
}

// Sealer encrypts the webhook secrets (auth.Keyring).
type Sealer interface {
	Seal(plaintext []byte) (string, error)
	Open(envelope string) ([]byte, error)
}

// Jobs enqueues River jobs (worker.Registry).
type Jobs interface {
	Insert(ctx context.Context, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
}

// Config configures a Service. The function-valued fields are resolved per call because the modules behind
// them may be disabled or not yet built.
type Config struct {
	Pool      *pgxpool.Pool
	Jobs      Jobs
	Sealer    Sealer
	Agents    func() Agents
	Runner    func() Runner
	Approvals func() Approvals
	Tokens    Tokens
	Notifier  Notifier
	// Connections runs the pre-flight check before a run starts; nil skips it.
	Connections func() Connections
	// CheckTarget refuses targets that cannot run automations (the generic agent).
	CheckTarget func(namespace, name string) error
	// PublicURL is the app's origin, for webhook URLs.
	PublicURL string
	Now       func() time.Time
	Logger    *slog.Logger
}

// Service owns automations, their triggers and runs.
type Service struct {
	cfg Config
	q   *db.Queries
}

// New creates the service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Service{cfg: cfg, q: db.New(cfg.Pool)}
}

// Domain errors; the RPC layer maps them to Connect codes.
var (
	ErrNotFound    = errors.New("automation not found")
	ErrInvalid     = errors.New("invalid automation")
	ErrUnavailable = errors.New("not available")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// runArgs is the River job that executes one run.
type RunArgs struct {
	RunID string `json:"run_id"`
	// Payload is the webhook body, or the schedule data of a cron fire; the prompt template is filled from it.
	Payload []byte `json:"payload"`
}

func (RunArgs) Kind() string { return "automations.run" }

func (RunArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 5} }

// trigger records one firing and queues its run. created is false when the trigger key was already used: the
// firing is a duplicate and nothing is queued.
func (s *Service) trigger(ctx context.Context, a db.Automation, key, description string, payload []byte) (run db.Run, created bool, err error) {
	tx, err := s.cfg.Pool.Begin(ctx)
	if err != nil {
		return run, false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	run, err = s.q.WithTx(tx).CreateRunIfAbsent(ctx, db.CreateRunIfAbsentParams{
		AutomationID: a.ID, TriggerKey: key, OwnerID: a.OwnerID, State: runQueued, TriggerDescription: description})
	if errors.Is(err, pgx.ErrNoRows) {
		return run, false, nil
	}
	if err != nil {
		return run, false, err
	}
	if _, err = s.cfg.Jobs.InsertTx(ctx, tx, RunArgs{RunID: fromPG(run.ID).String(), Payload: payload}, nil); err != nil {
		return run, false, err
	}
	return run, true, tx.Commit(ctx)
}

// ---- definitions ---------------------------------------------------------------------------------------

// definition is a validated automation ready to store.
type definition struct {
	name, template, policy string
	kind, cron, zone       string
	target                 []byte
	settings               []byte
	continuity, paused     bool
}

// validate checks a requested definition against the catalog and the trigger rules.
func (s *Service) validate(ctx context.Context, a *harnessv1.Automation) (definition, error) {
	d := definition{name: strings.TrimSpace(a.GetName()), template: a.GetPromptTemplate(), continuity: a.GetContinuity(), paused: a.GetPaused()}
	if d.name == "" || len(d.name) > 120 {
		return d, invalid("name is required (at most 120 characters)")
	}
	if _, err := parseTemplate(d.template); err != nil {
		return d, invalid("%v", err)
	}
	var err error
	if d.policy, err = policyName(a.GetPolicy()); err != nil {
		return d, invalid("%v", err)
	}
	switch t := a.GetTrigger().(type) {
	case *harnessv1.Automation_Schedule:
		d.kind, d.cron, d.zone = kindCron, strings.TrimSpace(t.Schedule.GetCron()), t.Schedule.GetTimeZone()
		if d.zone == "" {
			d.zone = "UTC"
		}
		if _, _, err := schedule(d.cron, d.zone); err != nil {
			return d, invalid("%v", err)
		}
	case *harnessv1.Automation_Webhook:
		d.kind = kindWebhook
	default:
		return d, invalid("a schedule or a webhook trigger is required")
	}
	target, err := s.checkTarget(ctx, a.GetTarget())
	if err != nil {
		return d, err
	}
	if d.target, err = protoJSON(target); err != nil {
		return d, err
	}
	d.settings, err = jsonBytes(notifySettings{OnlyApprovalOrFailure: a.GetNotifyOnlyApprovalOrFailure()})
	return d, err
}

// checkTarget accepts only specialized agents and teams that exist; the generic chat agent and models are refused.
func (s *Service) checkTarget(ctx context.Context, t *harnessv1.AgentTarget) (*harnessv1.AgentTarget, error) {
	if strings.TrimSpace(t.GetName()) == "" {
		return nil, invalid("an agent or team target is required")
	}
	e, err := s.lookup(ctx, t.GetName())
	if err != nil {
		return nil, err
	}
	return &harnessv1.AgentTarget{Name: e.Name, Kind: e.Kind}, nil
}

// lookup resolves an automation target and applies the target rules.
func (s *Service) lookup(ctx context.Context, name string) (catalog.Entry, error) {
	var agents Agents
	if s.cfg.Agents != nil {
		agents = s.cfg.Agents()
	}
	if agents == nil {
		return catalog.Entry{}, fmt.Errorf("%w: agents are not available", ErrUnavailable)
	}
	e, err := agents.Lookup(ctx, name)
	switch {
	case errors.Is(err, catalog.ErrNotFound):
		return e, invalid("unknown agent or team %q", name)
	case err != nil:
		return e, fmt.Errorf("%w: agents are temporarily unavailable", ErrUnavailable)
	}
	if s.cfg.CheckTarget != nil {
		if err := s.cfg.CheckTarget(e.Ref.Namespace, e.Ref.Name); err != nil {
			return e, invalid("%v", err)
		}
	}
	if e.Kind != harnessv1.AgentKind_AGENT_KIND_AGENT && e.Kind != harnessv1.AgentKind_AGENT_KIND_TEAM {
		return e, invalid("%q is not an agent or a team", name)
	}
	return e, nil
}

// newSecret returns a webhook secret: 32 random bytes, usable both as an HMAC key and as a bearer token.
func newSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "whsec_" + base64.RawURLEncoding.EncodeToString(b), nil
}

// sealSecret creates a webhook secret and its stored (encrypted) form.
func (s *Service) sealSecret() (secret string, stored []byte, err error) {
	if s.cfg.Sealer == nil {
		return "", nil, fmt.Errorf("%w: webhook secrets need HARNESS_SESSION_KEY", ErrUnavailable)
	}
	if secret, err = newSecret(); err != nil {
		return "", nil, err
	}
	envelope, err := s.cfg.Sealer.Seal([]byte(secret))
	return secret, []byte(envelope), err
}

// Create stores a new automation owned by the caller. The webhook secret is returned only here.
func (s *Service) Create(ctx context.Context, who Identity, a *harnessv1.Automation) (*harnessv1.Automation, string, error) {
	d, err := s.validate(ctx, a)
	if err != nil {
		return nil, "", err
	}
	p := db.CreateAutomationParams{OwnerID: pg(who.UserID), Name: d.name, TriggerKind: d.kind, Target: d.target,
		PromptTemplate: d.template, Policy: d.policy, NotificationSettings: d.settings, Continuity: d.continuity}
	var secret string
	if d.kind == kindCron {
		p.CronExpression.String, p.CronExpression.Valid = d.cron, true
		p.TimeZone.String, p.TimeZone.Valid = d.zone, true
	} else if secret, p.WebhookSecretEncrypted, err = s.sealSecret(); err != nil {
		return nil, "", err
	}
	row, err := s.q.CreateAutomation(ctx, p)
	if err != nil {
		return nil, "", err
	}
	if d.paused {
		if row, err = s.q.SetOwnedAutomationPaused(ctx, db.SetOwnedAutomationPausedParams{ID: row.ID, OwnerID: row.OwnerID, Paused: true}); err != nil {
			return nil, "", err
		}
	}
	return s.proto(row, nil), secret, nil
}

// Get returns one of the caller's automations.
func (s *Service) Get(ctx context.Context, who Identity, id uuid.UUID) (*harnessv1.Automation, error) {
	row, err := s.q.GetOwnedAutomation(ctx, db.GetOwnedAutomationParams{ID: pg(id), OwnerID: pg(who.UserID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	last, err := s.lastRuns(ctx, []db.Automation{row})
	if err != nil {
		return nil, err
	}
	return s.proto(row, last[row.ID]), nil
}

// List returns a page of the caller's automations, newest first, each with its last run.
func (s *Service) List(ctx context.Context, who Identity, limit, offset int32) ([]*harnessv1.Automation, error) {
	rows, err := s.q.ListOwnedAutomations(ctx, db.ListOwnedAutomationsParams{OwnerID: pg(who.UserID), Limit: limit, Offset: offset})
	if err != nil {
		return nil, err
	}
	last, err := s.lastRuns(ctx, rows)
	if err != nil {
		return nil, err
	}
	out := make([]*harnessv1.Automation, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.proto(r, last[r.ID]))
	}
	return out, nil
}

func (s *Service) lastRuns(ctx context.Context, autos []db.Automation) (map[pgtype.UUID]*harnessv1.Run, error) {
	ids := make([]pgtype.UUID, 0, len(autos))
	byID := map[pgtype.UUID]db.Automation{}
	for _, a := range autos {
		ids = append(ids, a.ID)
		byID[a.ID] = a
	}
	rows, err := s.q.ListLastRuns(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]*harnessv1.Run, len(rows))
	for _, r := range rows {
		a := byID[r.AutomationID]
		out[r.AutomationID] = runRow{ID: r.ID, AutomationID: r.AutomationID, ThreadID: r.ThreadID, State: r.State, Description: r.TriggerDescription,
			Error: r.Error, Title: r.Title, AutomationName: a.Name, Target: a.Target, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt}.proto()
	}
	return out, nil
}

// Update replaces the definition of an owned automation. The trigger type is fixed at creation: a webhook's
// secret is only ever shown on create or rotate, so switching a schedule to a webhook could not hand it over.
func (s *Service) Update(ctx context.Context, who Identity, a *harnessv1.Automation) (*harnessv1.Automation, error) {
	id, err := uuid.Parse(a.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	cur, err := s.q.GetOwnedAutomation(ctx, db.GetOwnedAutomationParams{ID: pg(id), OwnerID: pg(who.UserID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d, err := s.validate(ctx, a)
	if err != nil {
		return nil, err
	}
	if d.kind != cur.TriggerKind {
		return nil, invalid("the trigger type cannot be changed; create a new automation")
	}
	p := db.UpdateOwnedAutomationParams{ID: cur.ID, OwnerID: cur.OwnerID, Name: d.name, Target: d.target, PromptTemplate: d.template,
		Policy: d.policy, NotificationSettings: d.settings, Continuity: d.continuity, Paused: d.paused}
	if d.kind == kindCron {
		p.CronExpression.String, p.CronExpression.Valid = d.cron, true
		p.TimeZone.String, p.TimeZone.Valid = d.zone, true
	}
	row, err := s.q.UpdateOwnedAutomation(ctx, p)
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, who, fromPG(row.ID))
}

// Delete removes an owned automation; its runs go with it, their chats stay.
func (s *Service) Delete(ctx context.Context, who Identity, id uuid.UUID) error {
	n, err := s.q.DeleteOwnedAutomation(ctx, db.DeleteOwnedAutomationParams{ID: pg(id), OwnerID: pg(who.UserID)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Pause stops an automation from starting new runs (or lets it start them again). Runs in flight are not touched,
// and fire times that passed while it was paused are not made up.
func (s *Service) Pause(ctx context.Context, who Identity, id uuid.UUID, paused bool) (*harnessv1.Automation, error) {
	_, err := s.q.SetOwnedAutomationPaused(ctx, db.SetOwnedAutomationPausedParams{ID: pg(id), OwnerID: pg(who.UserID), Paused: paused})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, who, id)
}

// RotateSecret replaces the webhook secret of an owned webhook automation; the old one stops working at once.
func (s *Service) RotateSecret(ctx context.Context, who Identity, id uuid.UUID) (string, error) {
	secret, stored, err := s.sealSecret()
	if err != nil {
		return "", err
	}
	n, err := s.q.SetOwnedWebhookSecret(ctx, db.SetOwnedWebhookSecretParams{ID: pg(id), OwnerID: pg(who.UserID), WebhookSecretEncrypted: stored})
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", ErrNotFound
	}
	return secret, nil
}

// Test starts one real run of an owned automation. Its trigger key is unique, so it never collides with (or hides)
// a genuine trigger, and the run's description says it is a test. Webhook automations fill the template from
// the sample payload; schedules from the current time.
func (s *Service) Test(ctx context.Context, who Identity, id uuid.UUID, sample []byte) (*harnessv1.Run, error) {
	a, err := s.q.GetOwnedAutomation(ctx, db.GetOwnedAutomationParams{ID: pg(id), OwnerID: pg(who.UserID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	payload := sample
	if a.TriggerKind == kindCron {
		if payload, err = cronPayload(a, s.cfg.Now()); err != nil {
			return nil, err
		}
	}
	run, _, err := s.trigger(ctx, a, testKeyPrefix+uuid.NewString(), "Test run", payload)
	if err != nil {
		return nil, err
	}
	return runOf(run, a).proto(), nil
}

// ListRuns returns a page of an owned automation's runs, newest first, optionally filtered by state and start time.
func (s *Service) ListRuns(ctx context.Context, who Identity, id uuid.UUID, limit, offset int32, states []string, after pgtype.Timestamptz) ([]*harnessv1.Run, error) {
	if _, err := s.q.GetOwnedAutomation(ctx, db.GetOwnedAutomationParams{ID: pg(id), OwnerID: pg(who.UserID)}); errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	return s.views(ctx, db.ListRunViewsParams{AutomationID: pg(id), States: states, StartedAfter: after, PageSize: limit, PageOffset: offset})
}

func (s *Service) views(ctx context.Context, p db.ListRunViewsParams) ([]*harnessv1.Run, error) {
	rows, err := s.q.ListRunViews(ctx, p)
	if err != nil {
		return nil, err
	}
	// Active time excludes approval waits; one batched read covers the page's finished runs.
	var threads []pgtype.UUID
	for _, r := range rows {
		if finalState(r.State) && r.ThreadID.Valid {
			threads = append(threads, r.ThreadID)
		}
	}
	var waits map[uuid.UUID][]waitInterval
	if len(threads) > 0 {
		if waits, err = s.approvalWaits(ctx, threads); err != nil {
			return nil, err
		}
	}
	out := make([]*harnessv1.Run, 0, len(rows))
	for _, r := range rows {
		row := viewRow(r)
		if finalState(r.State) && r.ThreadID.Valid && r.FinishedAt.Valid {
			row.ActiveSeconds = activeSeconds(r.StartedAt.Time, r.FinishedAt.Time, waits[fromPG(r.ThreadID)])
		}
		out = append(out, row.proto())
	}
	return out, nil
}

// webhookURL is where senders post, or the bare path when the public origin is not configured.
func (s *Service) webhookURL(id uuid.UUID) string {
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/api/automations/" + id.String() + "/webhook"
}

func (s *Service) proto(a db.Automation, last *harnessv1.Run) *harnessv1.Automation {
	out := &harnessv1.Automation{
		Id: fromPG(a.ID).String(), Name: a.Name, Target: targetOf(a.Target), PromptTemplate: a.PromptTemplate, Policy: policyOf(a.Policy),
		NotifyOnlyApprovalOrFailure: loadSettings(a.NotificationSettings).OnlyApprovalOrFailure, Continuity: a.Continuity, Paused: a.Paused, LastRun: last,
	}
	if a.TriggerKind == kindCron {
		out.Trigger = &harnessv1.Automation_Schedule{Schedule: &harnessv1.ScheduleTrigger{Cron: a.CronExpression.String, TimeZone: a.TimeZone.String}}
	} else {
		out.Trigger = &harnessv1.Automation_Webhook{Webhook: &harnessv1.WebhookTrigger{Url: s.webhookURL(fromPG(a.ID))}}
	}
	return out
}
